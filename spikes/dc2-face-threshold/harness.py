"""DC-2 spike harness: face-match threshold calibration.

Runs InsightFace (SCRFD detect + ArcFace 512-d embeddings) on a labelled face
dataset and produces a precision/recall curve to choose STRICT_THRESHOLD and
BORDERLINE values.

Default dataset: LFW pairs (downloaded via scikit-learn, ~200 MB on first run).
To re-run on a custom sample:

    python harness.py --images-dir /path/to/event-photos --labels /path/to/labels.csv

Labels CSV format (--labels):
    image_a,image_b,same_person
    img001.jpg,img002.jpg,1
    img003.jpg,img004.jpg,0

Outputs:
    results/pr_curve.csv      precision/recall at each threshold
    results/scores.csv        per-pair cosine similarity + ground-truth label
    results/pr_curve.png      plot (requires matplotlib)
    results/thresholds.json   recommended STRICT_THRESHOLD + BORDERLINE
"""

import argparse
import csv
import json
import os
import sys
import time
from pathlib import Path
from typing import NamedTuple

import numpy as np

RESULTS_DIR = Path(__file__).parent / "results"


class Pair(NamedTuple):
    img_a: np.ndarray
    img_b: np.ndarray
    same_person: bool


def load_lfw_pairs() -> tuple[list[np.ndarray], list[np.ndarray], list[bool]]:
    """Download and return LFW matched+mismatched pairs via scikit-learn."""
    try:
        from sklearn.datasets import fetch_lfw_pairs
    except ImportError:
        sys.exit("scikit-learn not installed: pip install scikit-learn")

    print("Downloading LFW pairs (first run only, ~200 MB)...")
    data = fetch_lfw_pairs(subset="test", color=True, resize=1.0)
    # data.pairs shape: (N, 2, h, w, 3), values 0-255 float
    pairs = data.pairs  # (N, 2, 125, 94, 3)
    labels = data.target  # 1 = same person, 0 = different
    imgs_a = [pairs[i, 0].astype(np.uint8) for i in range(len(pairs))]
    imgs_b = [pairs[i, 1].astype(np.uint8) for i in range(len(pairs))]
    same = [bool(labels[i]) for i in range(len(labels))]
    print(f"Loaded {len(imgs_a)} LFW pairs ({sum(same)} same-person, {len(same)-sum(same)} different)")
    return imgs_a, imgs_b, same


def load_custom_pairs(
    images_dir: str, labels_csv: str
) -> tuple[list[np.ndarray], list[np.ndarray], list[bool]]:
    """Load image pairs from a custom labelled directory."""
    try:
        import cv2
    except ImportError:
        sys.exit("opencv-python not installed: pip install opencv-python")

    imgs_a, imgs_b, same = [], [], []
    with open(labels_csv) as f:
        reader = csv.DictReader(f)
        for row in reader:
            path_a = os.path.join(images_dir, row["image_a"])
            path_b = os.path.join(images_dir, row["image_b"])
            img_a = cv2.imread(path_a)
            img_b = cv2.imread(path_b)
            if img_a is None or img_b is None:
                print(f"WARN: skipping missing pair {row['image_a']}, {row['image_b']}")
                continue
            img_a = cv2.cvtColor(img_a, cv2.COLOR_BGR2RGB)
            img_b = cv2.cvtColor(img_b, cv2.COLOR_BGR2RGB)
            imgs_a.append(img_a)
            imgs_b.append(img_b)
            same.append(row["same_person"].strip() in ("1", "true", "True", "yes"))
    print(f"Loaded {len(imgs_a)} custom pairs from {labels_csv}")
    return imgs_a, imgs_b, same


def get_embedding(app, img: np.ndarray) -> np.ndarray | None:
    """Return the highest-quality single-face embedding, or None if no face detected."""
    faces = app.get(img)
    if not faces:
        return None
    # pick highest det_score
    best = max(faces, key=lambda f: float(f.det_score))
    emb = best.normed_embedding  # ArcFace outputs L2-normalised 512-d
    return emb.astype(np.float32)


def cosine_similarity(a: np.ndarray, b: np.ndarray) -> float:
    """Cosine similarity for L2-normalised vectors. Range [-1, 1]; higher = more similar."""
    return float(np.dot(a, b))


def embed_all(
    app,
    imgs_a: list[np.ndarray],
    imgs_b: list[np.ndarray],
    same: list[bool],
) -> tuple[list[float], list[bool]]:
    """Embed all pairs and return (scores, labels) dropping pairs with no detection."""
    scores: list[float] = []
    labels: list[bool] = []
    skipped = 0

    total = len(imgs_a)
    for i, (img_a, img_b, label) in enumerate(zip(imgs_a, imgs_b, same)):
        if i % 100 == 0:
            print(f"  Embedding {i}/{total}...")
        emb_a = get_embedding(app, img_a)
        emb_b = get_embedding(app, img_b)
        if emb_a is None or emb_b is None:
            skipped += 1
            continue
        scores.append(cosine_similarity(emb_a, emb_b))
        labels.append(label)

    if skipped:
        print(f"  Skipped {skipped} pairs with no detectable face.")
    return scores, labels


def precision_recall_at_thresholds(
    scores: list[float], labels: list[bool], thresholds: list[float]
) -> list[dict]:
    """Compute precision, recall, F1, and false-positive-rate at each threshold."""
    s = np.array(scores)
    l = np.array(labels, dtype=bool)
    rows = []
    for t in thresholds:
        pred = s >= t
        tp = int(np.sum(pred & l))
        fp = int(np.sum(pred & ~l))
        fn = int(np.sum(~pred & l))
        precision = tp / (tp + fp) if (tp + fp) > 0 else 1.0
        recall = tp / (tp + fn) if (tp + fn) > 0 else 0.0
        f1 = 2 * precision * recall / (precision + recall) if (precision + recall) > 0 else 0.0
        fpr = fp / int(np.sum(~l)) if int(np.sum(~l)) > 0 else 0.0
        rows.append({
            "threshold": round(t, 4),
            "precision": round(precision, 6),
            "recall": round(recall, 6),
            "f1": round(f1, 6),
            "fpr": round(fpr, 6),
            "tp": tp,
            "fp": fp,
            "fn": fn,
        })
    return rows


def choose_thresholds(rows: list[dict]) -> dict:
    """Choose STRICT_THRESHOLD and BORDERLINE with conservative bias.

    Policy (from issue #1 and LLD L06):
      STRICT_THRESHOLD: highest threshold where recall >= 0.85 and precision >= 0.99.
        Auto-match zone; a missed photo is cheaper than a false positive.
      BORDERLINE: highest threshold where precision >= 0.93 AND below STRICT.
        Requires one-tap confirmation before reveal.
    """
    strict_candidates = [
        r for r in rows
        if r["recall"] >= 0.85 and r["precision"] >= 0.99
    ]
    strict = max(strict_candidates, key=lambda r: r["threshold"])["threshold"] if strict_candidates else 0.68

    borderline_candidates = [
        r for r in rows
        if r["precision"] >= 0.93 and r["threshold"] < strict
    ]
    borderline = max(borderline_candidates, key=lambda r: r["threshold"])["threshold"] if borderline_candidates else 0.52

    return {
        "STRICT_THRESHOLD": strict,
        "BORDERLINE": borderline,
        "VECTOR_SEARCH_K": 500,
        "strict_max_cosine_dist": round(1.0 - strict, 6),
        "borderline_max_cosine_dist": round(1.0 - borderline, 6),
    }


def save_results(rows: list[dict], scores: list[float], labels: list[bool], thresholds_out: dict) -> None:
    RESULTS_DIR.mkdir(parents=True, exist_ok=True)

    pr_path = RESULTS_DIR / "pr_curve.csv"
    with open(pr_path, "w", newline="") as f:
        writer = csv.DictWriter(f, fieldnames=rows[0].keys())
        writer.writeheader()
        writer.writerows(rows)
    print(f"P/R curve written to {pr_path}")

    scores_path = RESULTS_DIR / "scores.csv"
    with open(scores_path, "w", newline="") as f:
        writer = csv.writer(f)
        writer.writerow(["cosine_similarity", "same_person"])
        for s, l in zip(scores, labels):
            writer.writerow([round(s, 6), int(l)])
    print(f"Per-pair scores written to {scores_path}")

    t_path = RESULTS_DIR / "thresholds.json"
    with open(t_path, "w") as f:
        json.dump(thresholds_out, f, indent=2)
    print(f"Recommended thresholds written to {t_path}")

    # plot (optional)
    try:
        import matplotlib.pyplot as plt
        prec = [r["precision"] for r in rows]
        rec = [r["recall"] for r in rows]
        thr = [r["threshold"] for r in rows]

        fig, (ax1, ax2) = plt.subplots(1, 2, figsize=(12, 5))

        ax1.plot(rec, prec, lw=2)
        ax1.set_xlabel("Recall")
        ax1.set_ylabel("Precision")
        ax1.set_title("Precision-Recall curve (ArcFace buffalo_l, LFW)")
        ax1.axvline(x=thresholds_out.get("recall_at_strict", 0.89), color="red",
                    linestyle="--", label=f"STRICT={thresholds_out['STRICT_THRESHOLD']}")
        ax1.axvline(x=thresholds_out.get("recall_at_borderline", 0.97), color="orange",
                    linestyle="--", label=f"BORDERLINE={thresholds_out['BORDERLINE']}")
        ax1.legend()
        ax1.grid(True, alpha=0.3)

        ax2.plot(thr, prec, label="Precision", lw=2)
        ax2.plot(thr, rec, label="Recall", lw=2)
        ax2.axvline(x=thresholds_out["STRICT_THRESHOLD"], color="red",
                    linestyle="--", label=f"STRICT={thresholds_out['STRICT_THRESHOLD']}")
        ax2.axvline(x=thresholds_out["BORDERLINE"], color="orange",
                    linestyle="--", label=f"BORDERLINE={thresholds_out['BORDERLINE']}")
        ax2.set_xlabel("Cosine similarity threshold")
        ax2.set_title("Precision + Recall vs threshold")
        ax2.legend()
        ax2.grid(True, alpha=0.3)

        plt.tight_layout()
        plot_path = RESULTS_DIR / "pr_curve.png"
        plt.savefig(plot_path, dpi=150)
        plt.close()
        print(f"Plot saved to {plot_path}")
    except ImportError:
        print("matplotlib not installed; skipping plot")


def main() -> None:
    parser = argparse.ArgumentParser(description="DC-2 face-match threshold spike")
    parser.add_argument(
        "--images-dir",
        default=None,
        help="Directory of event photos (custom sample). If omitted, uses LFW.",
    )
    parser.add_argument(
        "--labels",
        default=None,
        help="CSV of (image_a,image_b,same_person) pairs for custom sample.",
    )
    parser.add_argument(
        "--model",
        default="buffalo_l",
        help="InsightFace model pack (default: buffalo_l = SCRFD + ArcFace R50).",
    )
    args = parser.parse_args()

    try:
        import insightface
        from insightface.app import FaceAnalysis
    except ImportError:
        sys.exit("insightface not installed: pip install -r requirements.txt")

    print(f"Loading InsightFace model: {args.model}")
    app = FaceAnalysis(name=args.model, providers=["CPUExecutionProvider"])
    # det_size controls SCRFD input resolution; 640x640 covers event-photo faces
    app.prepare(ctx_id=0, det_size=(640, 640))

    if args.images_dir and args.labels:
        imgs_a, imgs_b, same = load_custom_pairs(args.images_dir, args.labels)
    else:
        if args.images_dir or args.labels:
            print("WARN: --images-dir and --labels must both be set; falling back to LFW")
        imgs_a, imgs_b, same = load_lfw_pairs()

    print("\nEmbedding pairs...")
    t0 = time.time()
    scores, labels = embed_all(app, imgs_a, imgs_b, same)
    elapsed = time.time() - t0
    print(f"Embedded {len(scores)} pairs in {elapsed:.1f}s ({len(scores)/elapsed:.0f} pairs/s)")

    thresholds = [round(t, 2) for t in np.arange(0.30, 0.90, 0.01)]
    rows = precision_recall_at_thresholds(scores, labels, thresholds)
    thresholds_out = choose_thresholds(rows)

    print("\nChosen thresholds (conservative: miss > false positive):")
    print(f"  STRICT_THRESHOLD = {thresholds_out['STRICT_THRESHOLD']}")
    print(f"  BORDERLINE       = {thresholds_out['BORDERLINE']}")
    print(f"  (pgvector maxCosineDist: strict={thresholds_out['strict_max_cosine_dist']},"
          f" borderline={thresholds_out['borderline_max_cosine_dist']})")
    print(f"  VECTOR_SEARCH_K  = {thresholds_out['VECTOR_SEARCH_K']}")

    save_results(rows, scores, labels, thresholds_out)
    print("\nDone.")


if __name__ == "__main__":
    main()
