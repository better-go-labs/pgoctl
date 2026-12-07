#!/usr/bin/env python3
"""DC-2 spike: calibrate face-match cosine thresholds for declick (issue #1).

This is a *retrieval* calibration that matches the product flow: one selfie
probe against a gallery of many event faces (open-set 1:N). It is not a
1:1 verification-pair benchmark, so the reported recall / FPIR reflect the
"find my photos" decision, not pair matching.

Default dataset: LFW (13,233 images), downloaded from HuggingFace on first run.
Embeddings are cached under results/cache so re-runs are instant.

Split (open-set protocol):
  - identity with >=2 usable images -> one image held out as a genuine probe,
    the rest enter the gallery, so a correct match exists.
  - identity with exactly 1 usable image -> used as a stranger probe and kept
    out of the gallery, so any match is a false positive (the G8 case).

Thresholds are cosine similarity (1.0 = identical):
  score >= STRICT      -> auto-match, no confirm
  BORDERLINE <= score < STRICT -> pending one-tap confirm
  score < BORDERLINE   -> not surfaced
pgvector uses cosine distance = 1 - similarity (face-gallery-lld.md:448).

Custom / real sample:
  python harness.py --images-dir /path/photos --labels labels.csv
  labels.csv columns: identity,image   (image path relative to --images-dir)
  Feed single-subject face crops: the harness embeds the largest detected face
  per image. For group photos, pre-crop each person first.

Outputs (results/): curve.csv, report.json, roc.png
"""
import argparse
import csv
import io
import json
import os
import time
import urllib.request

import numpy as np

LFW_URL = (
    "https://huggingface.co/datasets/bitmind/lfw/resolve/main/"
    "data/train-00000-of-00001.parquet"
)


def parse_identity(fn: str) -> str:
    base = fn[:-4] if fn.lower().endswith(".jpg") else fn
    i = base.rfind("_")
    return base[:i] if i > 0 and base[i + 1:].isdigit() else base


def download(url: str, dst: str) -> None:
    print(f"downloading {url.split('/')[-1]} (~180MB)...", flush=True)
    os.makedirs(os.path.dirname(dst), exist_ok=True)
    tmp = dst + ".part"
    with urllib.request.urlopen(url) as r, open(tmp, "wb") as f:
        total = int(r.headers.get("Content-Length", 0))
        got = 0
        while True:
            chunk = r.read(1 << 20)
            if not chunk:
                break
            f.write(chunk)
            got += len(chunk)
            if total:
                print(f"  {got * 100 // total}%", end="\r", flush=True)
    print()
    os.replace(tmp, dst)


def load_lfw(cache_dir: str):
    import pyarrow.parquet as pq

    path = os.path.join(cache_dir, "lfw.parquet")
    if not os.path.exists(path):
        download(LFW_URL, path)
    t = pq.read_table(path, columns=["image", "filename"])
    recs = []
    for fn, im in zip(t.column("filename").to_pylist(), t.column("image").to_pylist()):
        recs.append({"key": fn, "identity": parse_identity(fn), "bytes": im["bytes"]})
    return recs, "LFW (bitmind/lfw, HuggingFace parquet, 13,233 images)"


def load_custom(images_dir: str, labels_csv: str):
    recs = []
    with open(labels_csv, newline="") as f:
        for row in csv.DictReader(f):
            rel = (row.get("image") or "").strip()
            ident = (row.get("identity") or "").strip()
            if not rel or not ident:
                continue
            path = rel if os.path.isabs(rel) else os.path.join(images_dir, rel)
            if not os.path.exists(path):
                print(f"WARN: missing {path}", flush=True)
                continue
            with open(path, "rb") as im:
                recs.append({"key": path, "identity": ident, "bytes": im.read()})
    return recs, f"custom sample ({labels_csv})"


def load_cache(path: str):
    if not os.path.exists(path):
        return {}
    d = np.load(path, allow_pickle=True)
    out = {}
    for k, e, ok, nf in zip(d["keys"], d["emb"], d["ok"], d["nfaces"]):
        out[str(k)] = (e.astype(np.float32), bool(ok), int(nf))
    return out


def save_cache(path: str, cache: dict) -> None:
    os.makedirs(os.path.dirname(path), exist_ok=True)
    keys = list(cache.keys())
    emb = np.stack([cache[k][0] for k in keys]) if keys else np.zeros((0, 512), np.float32)
    ok = np.array([cache[k][1] for k in keys], dtype=bool)
    nf = np.array([cache[k][2] for k in keys], dtype=np.int32)
    tmp = path + ".tmp.npz"
    np.savez(tmp, keys=np.array(keys, dtype=object), emb=emb, ok=ok, nfaces=nf)
    os.replace(tmp, path)


def embed_all(recs, cache, cache_path, det_size: int):
    from PIL import Image
    from insightface.app import FaceAnalysis

    print("loading buffalo_l (downloads ~288MB on first run)...", flush=True)
    app = FaceAnalysis(
        name="buffalo_l",
        providers=["CPUExecutionProvider"],
        allowed_modules=["detection", "recognition"],
    )
    app.prepare(ctx_id=-1, det_size=(det_size, det_size))
    print("model ready", flush=True)

    todo = [r for r in recs if r["key"] not in cache or not cache[r["key"]][1]]
    done = 0
    t0 = time.time()
    for r in todo:
        try:
            arr = np.asarray(Image.open(io.BytesIO(r["bytes"])).convert("RGB"))
        except Exception:
            cache[r["key"]] = (np.zeros(512, np.float32), False, 0)
            continue
        bgr = arr[:, :, ::-1].copy()
        faces = app.get(bgr)
        if not faces:
            cache[r["key"]] = (np.zeros(512, np.float32), False, 0)
        else:
            f = max(faces, key=lambda x: (x.bbox[2] - x.bbox[0]) * (x.bbox[3] - x.bbox[1]))
            cache[r["key"]] = (f.normed_embedding.astype(np.float32), True, len(faces))
        done += 1
        if done % 500 == 0:
            save_cache(cache_path, cache)
            rate = done / (time.time() - t0)
            left = (len(todo) - done) / rate if rate else 0
            print(f"  {done}/{len(todo)} embedded  {rate:.1f} img/s  eta {left / 60:.1f} min", flush=True)
    save_cache(cache_path, cache)
    return cache


def calibrate(recs, cache, include_multiface: bool):
    keys = [r["key"] for r in recs]
    identities = {r["key"]: r["identity"] for r in recs}
    emb = np.stack([cache[k][0] for k in keys]).astype(np.float32)
    ok = np.array([cache[k][1] for k in keys], dtype=bool)
    nf = np.array([cache[k][2] for k in keys], dtype=np.int32)
    usable = ok & (nf == 1) if not include_multiface else ok

    groups = {}
    for i in np.where(usable)[0]:
        groups.setdefault(identities[keys[i]], []).append(int(i))
    for g in groups:
        groups[g].sort()

    multi = {k: v for k, v in groups.items() if len(v) >= 2}
    single = {k: v for k, v in groups.items() if len(v) == 1}

    gallery_idx, gallery_id = [], []
    genuine = []
    for ident in sorted(multi):
        idxs = multi[ident]
        genuine.append((idxs[-1], ident))
        for j in idxs[:-1]:
            gallery_idx.append(j)
            gallery_id.append(ident)
    impostor_probes = [v[0] for _, v in sorted(single.items())]

    G = emb[gallery_idx]
    G = G / (np.linalg.norm(G, axis=1, keepdims=True) + 1e-12)
    gid = np.array(gallery_id, dtype=object)

    gtrue, gtop1 = [], []
    for probe, ident in genuine:
        p = emb[probe]
        p = p / (np.linalg.norm(p) + 1e-12)
        sims = G @ p
        gtrue.append(float(sims[gid == ident].max()))
        gtop1.append(bool(gid[int(np.argmax(sims))] == ident))
    gtrue = np.array(gtrue)

    imp = []
    for probe in impostor_probes:
        p = emb[probe]
        p = p / (np.linalg.norm(p) + 1e-12)
        imp.append(float((G @ p).max()))
    imp = np.array(imp)

    grid = np.round(np.arange(0.10, 0.9001, 0.002), 3)
    rows = []
    for s in grid:
        hit = gtrue >= s
        fa = imp >= s
        tp, fp = int(hit.sum()), int(fa.sum())
        rows.append((float(s), float(hit.mean()), float(fa.mean()),
                     tp / (tp + fp) if (tp + fp) else 1.0, tp, fp))

    def pick(target):
        feas = [r for r in rows if r[2] <= target]
        if not feas:
            return None
        s, recall, fpir, prec, tp, fp = min(feas, key=lambda r: r[0])
        return {"target_fpir": target, "strict_similarity": s,
                "max_cosine_dist": round(1 - s, 3), "recall": round(recall, 4),
                "fpir": round(fpir, 6), "precision": round(prec, 4), "tp": tp, "fp": fp}

    picks = {name: pick(t) for name, t in
             {"1e-2": 1e-2, "5e-3": 5e-3, "1e-3": 1e-3, "1e-4": 1e-4}.items()}
    strict = picks["1e-3"] or picks["5e-3"] or picks["1e-2"]
    borderline = picks["1e-2"]
    return {
        "rows": rows,
        "gtrue": gtrue,
        "imp": imp,
        "counts": {
            "images_used": int(usable.sum()),
            "identities": len(groups),
            "multi_image_identities": len(multi),
            "single_image_identities": len(single),
            "gallery_faces": len(gallery_idx),
            "genuine_probes": len(genuine),
            "impostor_probes": len(impostor_probes),
        },
        "top1_accuracy": float(np.mean(gtop1)) if gtop1 else 0.0,
        "picks": picks,
        "strict": strict,
        "borderline": borderline,
    }


def build_report(dataset, counts, res):
    gt, imp = res["gtrue"], res["imp"]

    def pctl(x, p):
        return round(float(np.percentile(x, p)), 3) if len(x) else None

    strict, borderline = res["strict"], res["borderline"]
    return {
        "dataset": dataset,
        "model": "InsightFace buffalo_l = SCRFD-10GF det + ArcFace R50@WebFace600K, 512-d cosine",
        "provenance": "Research-only, web-scraped. Internal R&D only; do not ship or train product model on it.",
        "counts": counts,
        "top1_accuracy": round(res["top1_accuracy"], 4),
        "genuine_true_match_similarity": {
            "p05": pctl(gt, 5), "p25": pctl(gt, 25), "median": pctl(gt, 50),
            "p75": pctl(gt, 75), "p95": pctl(gt, 95),
        },
        "impostor_best_similarity": {
            "median": pctl(imp, 50), "p99": pctl(imp, 99),
            "p999": pctl(imp, 99.9), "max": round(float(imp.max()), 3) if len(imp) else None,
        },
        "fpir_resolution_limit": round(1.0 / max(1, len(imp)), 6),
        "operating_points": res["picks"],
        "recommended": {
            "STRICT_THRESHOLD_similarity": strict["strict_similarity"] if strict else None,
            "BORDERLINE_similarity": borderline["strict_similarity"] if borderline else None,
            "STRICT_maxCosineDist": strict["max_cosine_dist"] if strict else None,
            "BORDERLINE_maxCosineDist": borderline["max_cosine_dist"] if borderline else None,
            "k": 500,
        },
        "notes": [
            "STRICT = auto-reveal (score >= STRICT). BORDERLINE = pending one-tap (BORDERLINE <= score < STRICT).",
            "Thresholds are cosine similarity. pgvector distance = 1 - similarity.",
            "FPIR is the fraction of stranger probes that match any gallery face; it differs from 1:1 verification FPR.",
            "LFW is easier than candid South Asian wedding photos; validate on the consented event sample before locking.",
        ],
    }


def write_plot(res, path):
    try:
        import matplotlib
        matplotlib.use("Agg")
        import matplotlib.pyplot as plt
    except Exception as e:
        print("plot skipped:", e)
        return
    rows = res["rows"]
    fpir = np.array([r[2] for r in rows])
    rec = np.array([r[1] for r in rows])
    fig, ax = plt.subplots(1, 2, figsize=(13, 5))
    m = fpir > 0
    ax[0].plot(fpir[m], rec[m], lw=1.5)
    ax[0].set_xscale("log")
    ax[0].set_xlabel("FPIR (fraction of stranger selfies with any match)")
    ax[0].set_ylabel("Recall (genuine selfie matched to own face)")
    ax[0].set_title("Retrieval operating curve")
    ax[0].grid(True, which="both", alpha=0.3)
    for name, col in (("1e-3", "tab:red"), ("1e-2", "tab:orange")):
        p = res["picks"].get(name)
        if p:
            ax[0].scatter([max(p["fpir"], 1e-6)], [p["recall"]], color=col, zorder=5,
                          label=f"{name}: sim={p['strict_similarity']:.3f}")
    ax[0].legend()
    bins = np.linspace(0, 1, 100)
    ax[1].hist(res["imp"], bins=bins, alpha=0.6, label="stranger best-sim", density=True)
    ax[1].hist(res["gtrue"], bins=bins, alpha=0.6, label="genuine true-match-sim", density=True)
    if res["strict"]:
        ax[1].axvline(res["strict"]["strict_similarity"], color="red", ls="--", label="STRICT")
    if res["borderline"]:
        ax[1].axvline(res["borderline"]["strict_similarity"], color="orange", ls="--", label="BORDERLINE")
    ax[1].set_xlabel("cosine similarity")
    ax[1].set_title("Genuine vs stranger similarity")
    ax[1].legend()
    fig.tight_layout()
    fig.savefig(path, dpi=120)


def main():
    ap = argparse.ArgumentParser(description="DC-2 face-match threshold calibration")
    ap.add_argument("--images-dir", help="custom image dir (with --labels)")
    ap.add_argument("--labels", help="custom labels CSV: identity,image")
    ap.add_argument("--include-multiface", action="store_true",
                    help="keep images with >1 detected face (default: single-face only)")
    ap.add_argument("--det-size", type=int, default=640)
    ap.add_argument("--cache-dir", default=os.path.join("results", "cache"))
    ap.add_argument("--results-dir", default="results")
    ap.add_argument("--max-images", type=int, default=0, help="cap images (smoke test)")
    args = ap.parse_args()

    os.makedirs(args.results_dir, exist_ok=True)
    os.makedirs(args.cache_dir, exist_ok=True)

    if args.labels:
        recs, dataset = load_custom(args.images_dir or ".", args.labels)
    else:
        if args.images_dir:
            ap.error("--images-dir requires --labels")
        recs, dataset = load_lfw(args.cache_dir)

    if args.max_images:
        recs = recs[: args.max_images]
    print(f"dataset: {dataset}  ({len(recs)} images)", flush=True)

    cache_path = os.path.join(args.cache_dir, "embeddings.npz")
    cache = embed_all(recs, load_cache(cache_path), cache_path, args.det_size)

    res = calibrate(recs, cache, args.include_multiface)
    report = build_report(dataset, res["counts"], res)

    with open(os.path.join(args.results_dir, "report.json"), "w") as f:
        json.dump(report, f, indent=2)
    with open(os.path.join(args.results_dir, "curve.csv"), "w", newline="") as f:
        w = csv.writer(f)
        w.writerow(["similarity", "max_cosine_dist", "recall", "fpir", "precision", "tp", "fp"])
        for s, recall, fpir, prec, tp, fp in res["rows"]:
            w.writerow([s, round(1 - s, 3), round(recall, 4), round(fpir, 6), round(prec, 4), tp, fp])
    write_plot(res, os.path.join(args.results_dir, "roc.png"))

    print("\n" + json.dumps(report, indent=2))


if __name__ == "__main__":
    main()
