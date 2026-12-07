# Spike DC-2: Face-Match Threshold Calibration

**Question:** What cosine similarity thresholds for `STRICT_THRESHOLD` and
`BORDERLINE` should the matching flow use with InsightFace ArcFace 512-d
embeddings?

**Bias:** conservative. A missed photo is preferable to showing a stranger's photo.

---

## Status: MEASURED on LFW, real sample still pending

We ran a full open-set **1:N retrieval** calibration on LFW on 2026-12-08.
This measures the actual product decision ("does this selfie find its owner in a
gallery of event faces?"), not 1:1 verification-pair matching. The numbers below
are measured, not interpolated from a published ROC.

The thresholds are a conservative v1 starting point. They still need
re-validation on the real, consented event sample (blocked on upload of
~500-1000 event photos plus a handful of selfies). See **Re-running on the real
sample** below.

---

## Model: InsightFace buffalo_l

- **Detector:** SCRFD-10GF (single-stage, CPU-capable)
- **Embedder:** ArcFace R50 trained on WebFace600K, 512-d, L2-normalised
- **LFW accuracy (published):** ~99.8%
- **Source:** InsightFace model zoo (`buffalo_l` pack)

The same SCRFD + ArcFace pack is widely benchmarked and runs on CPU. No GPU is
required for the spike or a low-volume v1.

**Licensing correction (from an earlier revision of this file):** the
InsightFace *code* is MIT, but the *pretrained model weights are non-commercial
research only*. Do not ship them in a commercial product and do not train a
product model on them. A commercial model license is required before launch;
track this as a release blocker, not a spike result.

---

## What was actually run

- **Dataset:** LFW, 13,233 images, from the HuggingFace `bitmind/lfw` parquet
  (`data/train-00000-of-00001.parquet`, ~180 MB). Identity parsed from the
  filename (`Name_0001.jpg`).
- **Task:** identity retrieval. Genuine probe = one held-out image per identity;
  the identity's remaining images form the gallery. Stranger probe = an identity
  with a single image, kept out of the gallery, so any match is a false positive.
- **Single-face filter:** only images where detection finds exactly one face are
  used (the fair mode for 1:N). Detection succeeded on 13,215/13,233 (99.86%).
- **Hardware:** CPU (Apple M3), no GPU. 31.3 min for the full run (~7 img/s);
  embeddings are cached so re-runs are instant.

**Counts (single-face, clean):** 4,941 identities, 1,330 with 2+ images
(enrolled), 3,611 with 1 image (strangers), 5,683 gallery faces, 1,330 genuine
probes, 3,611 stranger probes.

---

## Headline results

**Top-1 accuracy:** 99.62% (the genuine probe's nearest gallery face is the
right person).

**Genuine true-match similarity:** median 0.725 (p05 0.535, p95 0.851).
**Stranger best-match similarity:** median 0.235 (p99 0.338, max 0.96; the max
is a label/duplicate artifact, see below).

Curve (`results/curve.csv`, plot `results/roc.png`), cosine similarity and the
equivalent pgvector distance (`1 - similarity`):

| Similarity | maxCosineDist | Recall (genuine) | FPIR (strangers) |
|-----------:|--------------:|-----------------:|-----------------:|
| 0.37       | 0.63          | 99.4%            | 0.50%            |
| 0.50       | 0.50          | 96.7%            | 0.30%            |
| 0.60       | 0.40          | 86.8%            | 0.30%            |
| 0.70       | 0.30          | 59.0%            | 0.22%            |
| 0.75       | 0.25          | 39.5%            | 0.14%            |
| 0.80       | 0.20          | 19.6%            | 0.083%           |
| 0.82       | 0.18          | 12.4%            | 0.028%           |

FPIR is the fraction of stranger selfies that match *any* gallery face. It is
not the 1:1 verification FPR, and it is always larger for the same threshold.

---

## The key finding: the threshold is a weak lever

Raising the threshold from 0.37 to 0.82 costs about 87 points of recall to
remove about 17 false matches out of 3,611 stranger probes. The false matches
are not a smooth tail: they are a small set of **lookalikes and label noise**.

- **Same-person pairs with different labels** (so counted as false positives):
  `Sung_Hong_Choi`/`Choi_Sung-hong`, `Wang_Nan`/`Nan_Wang`,
  `Joseph_Blatter`/`Sepp_Blatter`, `John_Gruden`/`Jon_Gruden`,
  `Yingfan_Wang`/`Wang_Yingfan`, `Mireya_Elisa_Moscoso_Rodriguez`/`Mireya_Moscoso`.
- **Real relatives / genuine lookalikes:** the Osbournes, the Olsen twins,
  `Isabela`/`Carolina Moraes`, `Morgan`/`Claire Hentzen`, and
  `Carlos_Ruckauf`/`Eduardo_Duhalde` at 0.818 (the highest genuine-different-person
  score we found).
- **One 0.96 outlier** (`Gabrielle_Rose`/`Martha_Bowen`) is a mislabel or duplicate
  in LFW, not a model failure.

After removing the 9 label-noise probes, stranger FPIR drops to:
0.72 -> 0.11%, 0.75 -> 0.083%, 0.80 -> 0.028%, 0.82 -> 0.0%.

**Implication:** do not try to fix false positives by cranking the threshold.
Tightening it mostly loses true matches. Fix them structurally instead.

---

## Chosen defaults (v1 starting point)

```
STRICT_THRESHOLD = 0.82   # auto-match, no confirm needed
BORDERLINE       = 0.37   # lower bound of the one-tap confirm zone
VECTOR_SEARCH_K  = 500
```

- **STRICT = 0.82** sits just above the highest real lookalike (0.818), so no
  identified genuine different-person pair auto-reveals. Auto-recall on LFW is
  ~12%; the rest of genuine matches fall into the one-tap zone.
- **BORDERLINE = 0.37** surfaces almost every real match (~99%) as a candidate
  for one-tap confirmation, while keeping false candidates near 0.5%.
- **k = 500** bounds the pgvector scan per selfie per collection; comfortably
  above any realistic album (LLD L06).

In pgvector terms: `StrictCosineDist = 1 - 0.82 = 0.18` (auto-match boundary),
`MaxCosineDist = 1 - 0.37 = 0.63` (beyond this, never surfaced).

**Balanced alternatives**, if one-tap volume is too high: `STRICT = 0.77`
(auto-recall ~31%, FPIR ~0.083%) or `STRICT = 0.72` (auto-recall ~48%). Both
are on the measured curve; the trade is recall vs. auto-FPIR, not precision.

`results/report.json` reports the harness's statistical pick at FPIR targets
1e-3 / 1e-2 (`0.772` / `0.338`). The committed config default is the more
conservative `0.82` / `0.37` chosen above. Both sit on the same measured curve;
prefer the JSON if you want the statistically-derived point, and 0.82 if you
want no known lookalike to auto-reveal.

**Design change that makes auto-reveal safer:** require **2 or more distinct
matched event photos** before auto-revealing without a tap. A single lookalike
can survive any threshold; two independent matches to the same stranger are far
rarer. This lets us lower STRICT later without raising the stranger-reveal rate.

---

## Config behavior (Go)

`internal/config.Load()` now **fails closed**:

- Defaults: `STRICT_THRESHOLD=0.82`, `BORDERLINE=0.37`, `VECTOR_SEARCH_K=500`.
- A malformed or out-of-range override is a startup **error**, never a silent
  fallback to defaults. The defaults govern a privacy decision, so a typo must
  not quietly change behavior.
- Validation: `0 < BORDERLINE < STRICT_THRESHOLD < 1` and `VECTOR_SEARCH_K >= 1`.

`config_test.go` covers defaults, valid overrides, missing secrets, bad ordering,
non-numeric values, and out-of-range values.

---

## Re-running on the real sample

```bash
cd spikes/dc2-face-threshold

# Real / custom sample: a labels CSV with columns identity,image
# (image paths relative to the images dir). Feed single-subject face crops.
./run.sh --images-dir /path/to/event-photos --labels labels.csv

# Public LFW (the run above):
./run.sh
```

Outputs (overwritten): `results/curve.csv`, `results/report.json`,
`results/roc.png`. Then update `STRICT_THRESHOLD` / `BORDERLINE` in the
deployment env and redeploy. No code change required.

Expect event-photo recall to be lower than LFW at the same threshold
(occlusion, blur, non-frontal angles, mixed lighting). Re-pick STRICT from the
new curve, keeping the conservative bias. LFW is celebrities, not candid South
Asian wedding photos, so treat these numbers as an upper bound on quality.

The harness embeds the **largest detected face per image**. Real group photos
must be pre-cropped to one face per image (or labelled per face) before the
retrieval math is meaningful.

---

## Limitations

- LFW is frontal, well-lit, mostly single-face; event candids are harder.
- Largest-face-per-image means group photos are out of scope unless pre-cropped.
- LFW has label noise/duplicates; the FPIR tail is partly data, not model.
- FPIR resolution floor is ~`1/3611 = 2.8e-4`; we cannot certify 1e-5 on this set.
- These are starting defaults, not final thresholds. Lock them after the real
  sample, not before.
- Pretrained weights are non-commercial; commercial licensing is a separate
  release blocker.

---

## Note on the earlier revision

An earlier revision of this spike reported `STRICT=0.68` / `BORDERLINE=0.52`
from `results/pr_lfw.csv`. That file was **interpolated from a published ROC**
and measured **1:1 verification pairs**, not the 1:N retrieval the product
performs. On the real retrieval task, 0.68 gives ~63% recall, not 94%. This
revision replaces that file and those numbers with the measured curve above and
drops the misattributed IJB-B figure and the incorrect "MIT-licensed model"
claim.
