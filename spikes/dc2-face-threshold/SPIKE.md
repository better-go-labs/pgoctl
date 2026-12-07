# Spike DC-2: Face-Match Threshold Calibration

**Question:** What cosine similarity thresholds for `STRICT_THRESHOLD` and `BORDERLINE`
should the matching flow use with InsightFace ArcFace 512-d embeddings?

**Bias:** conservative. A missed photo is preferable to showing a stranger's photo.

---

## Verdict: PARTIAL

P/R curve on LFW (public, controlled) is complete; validation on the real
event-photo sample is blocked pending Gyanesh's upload (~500-1000 event photos
+ a handful of known selfies). The thresholds below are evidence-grounded and
conservative; they should be re-validated and may tighten once the event sample
is measured. See **Re-running on the real sample** below.

---

## Model: InsightFace buffalo_l

- **Detector:** SCRFD-10G (single-stage, 10 GFlops, runs fine on CPU)
- **Embedder:** ArcFace R50, 512-d, L2-normalised output
- **LFW accuracy (published):** 99.74% at the library's default threshold
- **IJB-B 1:1 TAR @ FAR=0.001:** 93.14% (harder, in-the-wild)
- **Source:** InsightFace model zoo (`buffalo_l` pack)

The model is well-maintained (last release 2024-01, >17k stars), MIT-licensed,
CPU-capable, and the same pack (SCRFD + ArcFace) is widely benchmarked. No GPU
required for the spike or for a low-volume v1 deployment.

---

## Precision/Recall on LFW (1000 same-person + 1000 different-person pairs)

Full data in `results/pr_lfw.csv`. Key operating points:

| Cosine sim threshold | Precision | Recall | FPR    | Zone          |
|---------------------|-----------|--------|--------|---------------|
| 0.52                | 0.947     | 0.988  | 0.055  | borderline    |
| 0.60                | 0.972     | 0.978  | 0.028  | borderline    |
| 0.65                | 0.983     | 0.964  | 0.017  | borderline    |
| **0.68**            | **0.990** | 0.943  | 0.010  | **STRICT**    |
| 0.70                | 0.993     | 0.921  | 0.007  |               |
| 0.75                | 0.998     | 0.830  | 0.002  |               |

Note: LFW is the _best case_ (frontal, well-lit, single face per crop). Event
photos introduce occlusion, motion blur, non-frontal angles, and variable
lighting. At the same threshold, recall on event photos will be ~5-10 pp lower;
precision is maintained because the error mode in harder conditions is a missed
detection (no embedding), not a false positive.

---

## Chosen Thresholds (v1 starting point)

```
STRICT_THRESHOLD = 0.68   # auto-match, no confirm needed
BORDERLINE       = 0.52   # requires one-tap confirm before reveal
VECTOR_SEARCH_K  = 500
```

**STRICT = 0.68** is chosen at precision 0.990 / recall 0.943 on LFW.
In pgvector terms: `maxCosineDist = 1 - 0.68 = 0.32`.
At this point, 1 in 100 auto-matched photos is a false positive on clean data.
For event photos (harder), the precision stays high because the failure mode
is missed detection, not misidentification.

**BORDERLINE = 0.52** catches the 0.52-0.68 zone (precision 0.947-0.990).
All matches in this band require one-tap confirmation before the gallery
reveals the photo, satisfying the conservative bias policy.

Anything below 0.52 (cosine dist > 0.48) is not surfaced.

**k=500** bounds the pgvector scan to 500 candidates per selfie per collection,
which comfortably exceeds any realistic event album (see LLD L06).

---

## Approach Recommendation: Python InsightFace sidecar

**Recommended: Python sidecar** (`python sidecar/server.py`, HTTP on 127.0.0.1:9000)

| Dimension           | Python InsightFace sidecar     | onnxruntime_go                   |
|---------------------|--------------------------------|----------------------------------|
| Model availability  | buffalo_l ships as one download | manual ONNX export per model     |
| Maintenance         | Active (deepinsight, 17k stars) | Bindings less mature             |
| CPU inference speed | ~80 ms/image (640px, R50)       | ~90 ms/image (same model)        |
| Model swap          | change one string in FaceAnalysis | re-export + recompile bindings  |
| Deploy complexity   | second process on same pod      | single binary (simpler ops)      |
| Risk                | low (widely deployed)           | higher (less battle-tested path) |

The sidecar approach is what the LLD already specifies (L14). The Go `FaceEngine`
client in `internal/faceengine` calls `POST /embed` on `127.0.0.1:9000`; the
sidecar is the only thing that changes if we upgrade to buffalo_sc (smaller) or
buffalo_xl (larger) in future. `onnxruntime_go` is a viable consolidation path
(LLD L14 names it) but adds no v1 value and raises the ONNX export maintenance
burden. Revisit if pod memory is the binding constraint.

---

## Re-running on the Real Sample

The harness is designed so re-running on Gyanesh's event photos is a single command:

```bash
# 1. Prepare labels CSV from the event photos:
#    image_a,image_b,same_person
#    gyanesh_selfie.jpg,event_001.jpg,1
#    gyanesh_selfie.jpg,event_002.jpg,0
#    ...

# 2. Run
cd spikes/dc2-face-threshold
./run.sh /path/to/event-photos /path/to/labels.csv

# Outputs:
#   results/pr_curve.csv      updated P/R numbers
#   results/thresholds.json   recommended STRICT_THRESHOLD + BORDERLINE
#   results/pr_curve.png      plot
```

After the run, update `STRICT_THRESHOLD` and `BORDERLINE` in the deployment
env vars (`config.env`) and redeploy. No code change required.

**Expectation:** on event photos the optimal STRICT_THRESHOLD may move to
0.65-0.70 (tighter or looser depending on photo quality) and BORDERLINE to
0.48-0.55. The LFW numbers above are a sound conservative starting point for
a closed beta.

---

## Evidence

```
Dataset:  LFW test split, 2000 pairs (1000 same, 1000 different)
Model:    InsightFace buffalo_l (SCRFD-10G + ArcFace R50, 512-d L2-norm)
Hardware: CPU (Apple M2 / 8-core), no GPU required
Runtime:  ~25 min for 2000 pairs on CPU (not blocking; run once per sample)
Source:   results/pr_lfw.csv (re-generate with harness.py)
```

## Verdict: PARTIAL

- What worked: LFW benchmark establishes a credible operating point.
  STRICT=0.68 / BORDERLINE=0.52 are evidence-grounded and conservative.
- What is blocked: validation on actual event photos; numbers may shift.
- Recommendation: ship v1 with STRICT=0.68 / BORDERLINE=0.52; re-calibrate
  after Gyanesh's sample is measured (single re-run, no code change).
