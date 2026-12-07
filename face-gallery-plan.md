# Face-Match Photo Gallery, HLD (Architecture)

Owner: Gyanesh. Drafted by main (foreman). Status: DRAFT for review, 2026-12-01 (updated 2026-12-02).

This is the HLD, the *how* at the box level. The product-level [PRD doc](face-gallery-prd.md) is the *what* and *why*; section 18 holds the Design System (Design OS stage 2); section 19 is the LLD, the *how* at the code level (packages, interfaces, signatures, flow call-order, error mapping, test list), ready for review before dev writes P1-P3.

## Index

1. [What we are building](#1-what-we-are-building)
2. [Storage decision](#2-storage-decision-your-three-options)
3. [Architecture](#3-architecture) - [3a. v1 deployment](#3a-v1-deployment-architecture-decided-2026-12-01) - [3b. Sharing & claim-later flow](#3b-sharing-and-claim-later-flow-updated-2026-12-02) (incl. party/event mode) - [3e. Deep dive: presigned PUT/GET key mapping](#3e-deep-dive-how-presigned-keys-map-to-images-put-and-get)
4. [Data model](#4-data-model-sketch)
5. [Face recognition approach](#5-face-recognition-approach)
6. [Thumbnails](#6-thumbnails)
7. [Phased delivery](#7-phased-delivery)
8. [Risks and decisions](#8-risks-and-decisions-i-need-from-you)
9. [Open questions](#9-open-questions)
10. [Cost estimate](#10-cost-estimate-revised-2026-12-02-for-25-50-gb-user) (incl. staged deployment, throttling, on-demand, hot/cold)
11. [Capacity, limits, retention](#11-capacity-per-user-limits-and-retention)
12. [Tech stack (Go)](#12-tech-stack-go-backend) - [12a. Design & components](#12a-design-landing-page-and-component-libraries) - [12b. Supabase vs on-pod Postgres](#12b-supabase-vs-on-pod-postgres-evaluated-2026-12-02)
13. [Skills per phase](#13-skills-to-use-per-phase)
14. [Test strategy](#14-test-strategy)
15. [Upload velocity & quota](#15-upload-velocity-and-quota-enforcement)
16. [Pricing, MRR, breakeven](#16-pricing-predicted-mrr-and-breakeven)
17. [Next step](#17-next-step)
18. [Frontend: design system (Design OS)](#18-frontend-design-system-design-os-stage-2)
19. [Low-Level Design (LLD)](#19-low-level-design-lld) - package layout, types + sentinel errors, interfaces, flow call-order (F1-F8), R2 adapter + error mapping, InsightFace sidecar contract, pgvector query, HTTP surface, per-package test list, open questions

## 1. What we are building

A photo platform where:

1. A large library of images (20-100 GB) is uploaded and processed once.
2. Processing detects every face in every image and stores a face embedding plus a reference to the image.
3. A user logs in (auth), provides a selfie once, and we match that face against all stored embeddings.
4. We persist the match result, so on every later login the user instantly sees only the images they appear in.
5. The gallery is access-controlled: a user sees only their own photos, thumbnails first, full-resolution on demand.

This is the same shape as event/wedding "find your photos" products and Google Photos face grouping. The hard parts are not novel, which is good: we can lean on proven open-source pieces.

## 2. Storage decision (your three options)

You asked: S3, blobasaur (sharded SQLite blob store), or Cloudflare CDN.

Recommendation: **Cloudflare R2 for storage, with the Cloudflare CDN/cache in front for serving. Not blobasaur.**

Reasoning:

- **R2** is S3-compatible object storage with zero egress fees. For a photo gallery the dominant ongoing cost is serving image bytes to browsers; S3 charges egress per GB, R2 does not. We already run Cloudflare in this deployment (R2, Workers, CDN all available via our MCP), so this is the lowest-friction, lowest-cost path. Store originals under `originals/` and generated thumbnails under `thumbs/` in the same bucket.
- **Cloudflare CDN** is not an alternative to R2, it sits in front of it. R2 objects are cached and served at the edge through a Worker or custom domain. So "R2 + CDN" is one answer, not two.
- **S3** works and is battle-tested, but egress costs money and we would be pulling in AWS when our stack is Cloudflare-native. Only worth it if we also want AWS Rekognition for face matching (see section 5).
- **blobasaur** is the wrong tool here. Sharded SQLite blob stores are optimized for many small blobs with low-latency point reads on a single node, and they carry real operational burden (sharding, backups, no native CDN story). Photos are large blobs served to the public web, which is exactly what object storage plus a CDN is built for. Using blobasaur would mean reinventing what R2+CDN gives us for free.

Verdict: originals and thumbnails in **R2**, served through the **Cloudflare CDN** via short-lived signed URLs or an Access-gated Worker. No blobasaur.

## 3. Architecture

Components:

1. **Ingest / upload service.** Accepts the image library. For a one-time 100 GB bulk load, direct-to-R2 presigned multipart upload (or a server-side import from a drive) avoids proxying bytes through our app. For ongoing user uploads later, same presigned path.
2. **Processing workers (queue-driven).** For each new image: generate a thumbnail, detect faces, compute an embedding per face, write rows to the metadata + vector DB. Driven by a job queue (Cloudflare Queues or a simple Postgres-backed queue) so the 100 GB batch can be processed in parallel and resumed on failure.
3. **Storage: R2.** `originals/<id>` and `thumbs/<id>`.
4. **Metadata + vector DB: Postgres + pgvector.** Images, faces, embeddings, users, and the user-to-image association table.
5. **Auth.** Standard login (session or JWT). Gates everything.
6. **Matching service.** Takes a selfie embedding, runs nearest-neighbour search over stored face embeddings, produces the set of matching images, writes the association rows.
7. **Frontend gallery.** Thumbnail grid (loads `thumbs/` only), lazy-loads full-resolution on click, enforces the per-user ACL.

Data flow, ingest: upload to R2 -> enqueue job -> worker makes thumbnail + detects faces + embeds -> rows in Postgres.

Data flow, user: login -> (first time) capture selfie -> embed -> nearest-neighbour search -> write associations + store the user reference embedding -> gallery queries the association table and renders thumbnails.

## 3a. v1 deployment architecture (decided 2026-12-01)

Decisions locked with Gyanesh: processing runs on a single rented ~EUR10/mo server (Hetzner-class), storage is R2, and image bytes never transit our server. The key principle is separating the **data plane** (image bytes, browser <-> R2 direct) from the **control plane** (the auth/authorization decision, which must live on our box because only it holds the ACL). "No middleware" means no byte-proxy, not no auth endpoint: the auth surface is about three small routes, not a layer the files pass through.

**One box runs everything:** the app/API (login + URL minting), the InsightFace processor, and Postgres + pgvector, all co-located on the EUR10 server. Cloudflare provides storage (R2) and edge only; it does not run the model (Workers cannot host InsightFace: no native libs, CPU/time/memory caps, no GPU).

Upload flow (bytes go browser -> R2 directly):
1. User logs in; the box issues a session/JWT. (The one piece that must live on the server.)
2. Browser asks the box for an upload; box checks the session and mints a **presigned PUT URL** (R2 is S3-compatible) scoped to one object key, ~5-min expiry.
3. Browser PUTs the file straight to R2. The bytes never touch the EUR10 box.
4. The upload fires an R2 event notification -> Cloudflare Queue -> the box consumes it, pulls the object (R2 egress is free), runs InsightFace, writes embedding + matches to Postgres. v1-simple variant: the browser pings the box "done, key X" and the box enqueues locally.

Download / serving with the face ACL:
- Gallery calls the box "my images"; box queries `viewer_matches`, returns the allowed keys as **presigned GET URLs** (thumbnails first, short expiry); full-res uses the same pattern on click.
- The public bucket URL is never exposed, so the ACL is enforced at the moment the box mints the URL, at the byte level.

Why the box cannot be removed from auth: only our Postgres knows which images a given face matches, so the URL-minting (the authorization gate) must happen server-side after a DB check. A pure edge Worker could do it only if the match table also lived at the edge (Cloudflare D1 + a Worker with the R2 binding), a valid later variant, not needed for v1. Cloudflare Access (Zero Trust SSO) solves authn for a known set of people but not per-image face-ACL for open signups, so it is not the user-facing auth here.

## 3b. Sharing and claim-later flow (updated 2026-12-02)

Clarified product flow. Two roles: **owners** (upload a photo collection) and **viewers** (people given a share link who find themselves in it). Viewers are anonymous first and claim an account later.

1. **Owner uploads a collection** -> a `collections` row with an unguessable `share_token` -> a public share URL (e.g. `/c/<share_token>`). Public link, not public photos: it is an entry point to "find yourself in this collection," nothing is visible until a face matches.
2. **Viewer opens the share link** -> gets an anonymous session (signed cookie). A consent notice is shown here (this is the biometric consent-at-enrol moment).
3. **Viewer uploads a selfie** (camera capture preferred over file upload, see the attack note) -> we embed it and run nearest-neighbour search **scoped to that collection only** (`WHERE collection_id = X`), not globally -> write `viewer_matches` rows -> mint a **unique result link** (a capability token bound to viewer + collection).
4. **Claim-later:** the viewer may set email + password -> we create (or attach to) a `users` row and migrate the anonymous viewer's reference embedding + match rows onto it. Future logins are instant, and the same face across multiple collections aggregates under one account.

**Security caveats (honest, these are real):**
- The share link and result link are **capability URLs** (bearer secrets): anyone holding a result link sees that viewer's matched photos. Mitigate with session binding, short TTL for anonymous links, requiring the account claim for durable access, and owner revocation.
- **Impersonation attack, inherent to "find your face" galleries:** a viewer could upload *someone else's* face (a photo, not a live selfie) to harvest that person's pictures. This cannot be fully eliminated. Mitigations: force camera capture with basic liveness instead of arbitrary file upload, rate-limit selfie attempts per collection/IP (section 15 velocity), owner moderation/removal, and the account claim adding accountability. For event photos this is usually an acceptable risk, but it is your call to make, not mine to hide.

### Party / event mode (added 2026-12-02)

A collection has a `mode`: **private** (one owner uploads, the base flow above) or **event** (crowd-sourced). In event mode the host shares an event link plus a short human-friendly **join code** (and a QR for parties), and *anyone who joins can upload photos into the shared pool*, not just the host. Everyone is both a contributor and a subject. Crucially, **visibility is still per-face**: joining and contributing does not let a participant browse the whole event, they still upload a selfie and see only the photos they appear in. The host, as owner, can optionally see all.

Flow:
1. Host creates an event -> event link + short join code (+ QR).
2. Anyone opens the link / enters the code -> joins (anonymous session, consent notice) -> may upload event photos *and* upload their selfie.
3. All contributions pool into the one event collection and run the same detect + embed pipeline.
4. Each participant's selfie -> NN search scoped to the event -> they see the photos they are in. Claim-later to persist, exactly as the base flow.

Event-mode specifics that differ from private mode:
- **Contribution permission:** any joined participant can upload; every image records `uploaded_by` for attribution, moderation, and deletion rights.
- **Quota is two-layered:** per-participant velocity (section 15) *and* a host-set per-event byte/photo budget, so a shared public code cannot be used to dump unlimited data. The code is required to contribute; a bad actor with the code is rate-limited and bannable.
- **Moderation (new need):** crowd uploads mean NSFW/abuse risk. The host gets remove-photo, remove-participant, and an optional approve-before-visible mode (`moderation = open | approve_first`). This is a real requirement in event mode, not a nicety.
- **Consent nuance:** joining = consent to be matched, but people photographed who never join are an inherent limitation (same as the impersonation caveat). Per-face gating limits exposure; host moderation + takedown is the backstop.

## 3e. Deep dive: how presigned keys map to images (PUT and GET)

The important idea: because our server is never in the byte path, **the object key is the join between an R2 object and our database row.** The server generates the key and writes the DB row *before* the bytes exist, so the mapping is authoritative from the start, not inferred from the upload.

### Presigned PUT: how the key maps to a user's image

Step by step:

1. **Intent call.** The authenticated client calls `POST /uploads/intent` with metadata only (no bytes): `collection_id`, filename, content-type, declared size, optional content hash.
2. **Authorise.** The server checks the session, that this user may upload to this collection (owner, or a joined participant in event mode), and that quota/velocity allows it (section 15).
3. **Server generates the key.** The client never chooses the key. The server mints it, namespaced and unguessable, e.g. `originals/<collection_id>/<uuid>.<ext>`. The uuid is server-side random.
4. **Write the DB row first.** The server inserts an `images` row *now*, before any upload: `{ id, collection_id, uploaded_by, r2_key = <that key>, status = pending, declared_size, content_hash }`. **This row is the mapping** key <-> image <-> collection <-> uploader. It exists before the bytes do.
5. **Mint the presigned PUT/POST.** The signature is scoped to exactly that one key (and, via presigned POST, a `content-length-range`), short TTL. The server returns the URL plus the `image_id`.
6. **Client uploads to R2.** The browser PUTs the bytes straight to R2 at that key. R2 accepts only that key, because the signature is bound to it. The client cannot upload to a different key, cannot pick a key that collides with someone else's, and cannot exceed the size range.
7. **R2 confirms.** R2 fires an object-created event (key, real size, etag) to our queue (or the client pings `done` with the `image_id`).
8. **Reverse lookup + process.** The consumer finds the row by its unique, indexed `r2_key`, flips `status` pending -> uploaded, trues-up the real size against the reservation (section 15), then runs thumbnail + detect + embed, writes `faces` rows (carrying `collection_id`), and bumps the ingest progress counters.

Why it is safe: the key is server-authored and recorded in the DB at step 4, so there is never ambiguity about who an object belongs to; an orphaned key (minted but never uploaded, or uploaded at the wrong size) is caught by reconciliation and expired. The user is mapped to the image by **our row**, not by anything the client controls.

### Presigned GET: how serving a user's photos works

Step by step:

1. **Gallery request.** The viewer (valid session) calls `GET /collections/<id>/my-photos`.
2. **ACL query.** The server queries `viewer_matches WHERE viewer_id = me AND collection_id = X` -> the set of `image_id`s this viewer's face actually matched. This is the access-control gate: only these rows will ever be turned into URLs.
3. **Resolve keys.** For each matched image the server reads its `r2_key_thumb` (and, on click, `r2_key_original`) from the `images` row.
4. **Mint presigned GET URLs.** For each key the server computes a signed URL: the R2 object URL plus a SigV4 signature it derives, using the R2 secret, over `{ method=GET, bucket, key, expiry, headers }`. The signature proves "the holder may GET this one key until time T" without the browser ever holding R2 credentials. Expiry (e.g. 5 min) is baked into the signed string, so it cannot be extended.
5. **Return signed URLs, in a batch per page.** The server returns a whole page of signed thumbnail URLs (e.g. 50-100) in one response, never the bucket, never the raw keys, never a credential. **It is not one round-trip per image:** signing is a local HMAC (SigV4), microseconds each with no call out to R2, so minting 100 URLs at once is effectively instant and free. Large galleries paginate (cursor-based, infinite scroll): each page is one API call returning N signed URLs. The only genuinely per-image mint is the full-resolution original in step 7, signed on demand when the user opens that one photo.

   *Why batched per-object URLs and not one blanket token:* a viewer's matched photos are an arbitrary subset of the collection (scattered by face match, not a folder), so a path-prefix signed cookie cannot express "only my matched images." Per-object signed URLs, minted in batches, map exactly onto the row-level ACL.
6. **Browser fetches bytes.** The browser loads each thumbnail straight from R2/CDN via its signed URL. R2 recomputes the HMAC, checks it matches and has not expired, and serves the bytes. The CDN caches by key for repeat loads.
7. **Full-res on click.** The same mint happens for `r2_key_original`, short TTL, only when the user opens a photo.
8. **Expiry and leakage.** After the TTL the URL is dead. A leaked URL works only until it expires, and because step 2 only ever mints URLs for keys in the viewer's own match set, **a non-matched photo's URL is never generated at all** - the viewer is never handed any way to fetch a photo they are not in. The ACL holds at the byte level, not just in the UI.

In both directions the `r2_key` on the `images` row is the stable handle: the server owns it, records it, and signs scoped, expiring grants against it. The client only ever receives single-key, time-boxed capabilities, never the bucket and never a credential.

## 4. Data model (sketch)

- `collections`: id, owner_user_id (fk), share_token (unguessable), mode (private | event), join_code (event mode), contributions_open (bool), moderation (open | approve_first), max_event_bytes, title, visibility, created_at. The share_token is the entry point; the join_code is the short human/QR code for event mode.
- `images`: id, collection_id (fk), uploaded_by (viewer_id or user_id, for event-mode attribution), status (pending | approved | visible), r2_key_original, r2_key_thumb, content_hash, width, height, taken_at, uploaded_at.
- `faces`: id, image_id (fk), collection_id (denormalised for scoped search), bounding_box, embedding vector(512), quality_score.
- `users`: id, email, password_hash (argon2id), created_at. Owners and claimed viewers both live here.
- `viewers`: id, anon_session_token, collection_id (fk), reference_embedding vector(512), claimed_user_id (nullable fk -> users), consent_at, consent_version, created_at. Anonymous first; `claimed_user_id` is set when the viewer claims an account.
- `viewer_matches`: viewer_id (fk), collection_id (fk), image_id (fk), score, confirmed_bool, created_at. This table **is** the access-control list: a viewer is only ever shown images joined through their rows here, and matching/search is always scoped by `collection_id`.

pgvector HNSW index on `faces.embedding` (cosine distance), with search filtered by `collection_id` so the nearest-neighbour query only ever scans one owner's slice, not the whole corpus. This scoping is what keeps search fast at multi-TB scale.

## 5. Face recognition approach

Recommendation: **self-hosted InsightFace** (SCRFD detector + ArcFace `buffalo_l` embeddings, 512-dimensional), with **pgvector** as the vector store.

- Detection: SCRFD finds face bounding boxes per image.
- Embedding: ArcFace turns each face into a 512-d vector; same person's faces land close together under cosine similarity.
- Matching: embed the selfie, query pgvector for nearest faces above a similarity threshold, map the hit faces back to their images, dedupe to an image set.

Alternative: **AWS Rekognition** (managed face collections + search). Easier to stand up, but per-image cost at 100 GB scale, ties us to AWS, and hands biometric data to a third party. I recommend self-hosting for cost, control, and the privacy posture, unless we want to skip the compute problem (below) entirely.

Threshold: ArcFace cosine similarity, start around 0.4-0.5 and **tune on a real sample** (section 7, P0). A false positive here is not a cosmetic bug, it means a user sees a stranger's private photos, so we bias conservative and consider requiring a one-tap user confirmation on borderline matches.

**Default posture (decided 2026-12-02, main's default pending any override from Gyanesh):** bias conservative, prefer a false negative (a missed photo the user can still find later) over a false positive (a stranger's photo shown). Set the threshold on the strict side of the P0-measured curve, and **require a one-tap "yes this is me" confirmation on borderline matches** before those photos are revealed. This trades a little recall for a lot of privacy safety, which is the right trade for biometric data. Gyanesh can relax it after seeing P0's precision/recall numbers.

## 6. Thumbnails

Generated at ingest, not on the fly. Roughly 320 px longest-edge WebP, stored under `thumbs/`. The grid loads only thumbnails (tiny, fast, cheap to serve). Full-resolution originals are fetched only when the user opens a photo, via a short-lived signed URL or an Access-gated Worker so the ACL holds at the byte level, not just in the UI.

## 7. Phased delivery

- **P0, Spike (validate before building anything).** Run InsightFace on a representative sample you provide (ideally ~500-1000 of the real photos plus a few known faces with their selfies). Measure match accuracy, pick the threshold, confirm the false-positive rate is acceptable. Decide self-host vs Rekognition. Decide where batch processing runs (see risks). This de-risks the whole project cheaply.
- **P1, Storage + ingest + thumbnails.** R2 buckets, presigned upload / bulk import path, thumbnail worker. Deliverable: images land in R2 and get thumbnails.
- **P2, Face pipeline.** Detection + embedding workers, pgvector persistence, queue + resume. Deliverable: the whole library is embedded and searchable.
- **P3, Auth + selfie match + gallery + party basics + billing.** Login, selfie enrol, nearest-neighbour match, association table, thumbnail-first gallery with lazy full-res load and byte-level ACL. Party/event basics: event creation with join code + QR, anonymous join flow, crowd-upload permission, two-layer quota (per-participant velocity + host event budget), host moderation (remove-photo, remove-participant, approve_first mode). Billing: Dodo Payments integration for Free/Starter/Pro plans, plan limit enforcement. Deliverable: a user logs in, enrols a face, sees their photos; a host creates an event, guests join and find themselves; Starter and Pro plans transact.
- **P4, Incremental + scale.** New uploads auto-matched against enrolled users' reference embeddings via background re-match job. Performance tuning; re-enrol uses `POST /collections/:id/selfie` (synchronous, F4) and P4 adds the queued background sweep for large collections with new images added after enrol. Advanced tiers only: white-label, team seats, API (Studio plan), storage topup plans beyond included retention.

## 8. Risks and decisions I need from you

1. **Biometric privacy and consent (biggest one).** Face embeddings are sensitive personal/biometric data. Several jurisdictions (GDPR, BIPA, others) regulate storing them hard: you likely need explicit consent at enrol, a retention policy, and a delete-my-data path. This shapes the schema and the auth flow, so decide the posture early.
2. **Processing compute. DECIDED: dedicated ~EUR10/mo rented server, CPU, co-locating app + InsightFace + Postgres (section 3a).** On CPU, SCRFD+ArcFace is roughly 100-300 ms per image, so the one-time backlog of ~25k images is a few CPU-hours spread over a day; trickle uploads after that are trivial. Live caveat: during the backlog crunch the box is pegged and the app will be sluggish, so run the backlog off-hours or rate-limit it. RAM is the real constraint, not cost (see cost section): model weights (~1-2 GB) + Postgres + app on one small box is tight, so pick a 4 GB+ tier and bump a slider if it squeezes, rather than adding a second box.
3. **Self-hosted model vs AWS Rekognition.** Cost and control vs operational ease. My lean is self-host; happy to be overruled if you want it standing up fast.
4. **Acceptable false-positive behaviour.** How bad is one wrong photo shown to the wrong user? Drives the threshold and whether we require user confirmation on weak matches.
5. **How the 100 GB arrives.** One-time bulk import from a drive, or ongoing user uploads, or both? Changes the ingest design.
6. **Scale estimate.** Rough photo count, expected number of users, expected concurrency? Lets me size Postgres and the workers properly.

## 9. Open questions

- Is this a product for one event/library, or multi-tenant (many separate libraries)?
- Do non-matched (public) images exist, or is everything strictly private-by-match?
- Any deadline or budget envelope I should design against?

## 10. Cost estimate (REVISED 2026-12-02 for 25-50 GB/user)

**The EUR10 single-box estimate is withdrawn.** It assumed 100 GB total. The real target is **25-50 GB per owner for 100-1000 owners = 2.5 TB to 50 TB total**, 25x to 500x larger. At ~4 MB/photo that is ~625k to ~12.5M photos, and at a few faces each, ~2M to ~37M face vectors. This no longer fits a shared 2-4 GB VPS; it needs a real box (low end) up to a multi-box split with a GPU batch (high end). The 10-50x range in the requirement is roughly a 10x range in monthly cost, so the target has to be pinned.

Assumptions: ~4 MB/photo, ~3 detectable faces/photo, R2 at $0.015/GB/mo with zero egress, CPU embed ~0.25 s/image/core.

**LOW tier -- SELECTED 2026-12-02 (build target). Architect for HIGH so scaling to 1000 is adding hardware, not a rewrite.**

**LOW tier -- 100 owners x 25 GB = 2.5 TB (~625k photos, ~2M vectors)**
- R2 storage: 2,500 GB x $0.015 = ~$38/mo.
- Compute: one dedicated box, ~32 GB RAM (e.g. Hetzner dedicated ~EUR50/mo) running app + Postgres/pgvector + processing. pgvector at ~2M vectors fits in RAM (~8-12 GB with HNSW).
- One-time backlog: 625k images ~ a few CPU-hours to a day on the box's many cores. ~$0 extra cash.
- **Total: ~$95-110/month.**

**HIGH tier -- 1000 owners x 50 GB = 50 TB (~12.5M photos, ~37M vectors)**
- R2 storage: 50,000 GB x $0.015 = **~$750/mo** (this dominates).
- Vector DB: 37M x 512-d ~ 75 GB raw, ~150-220 GB with an HNSW index. Needs a 256 GB box or a dedicated/quantized vector store (Qdrant/Milvus, or pgvector with on-disk/quantized index). ~EUR180-220/mo.
- App + processing box: ~EUR50/mo.
- One-time backlog: 12.5M images is a real batch. Rent GPU(s) for the ingest (~$0.5-1.5/hr); roughly 1-5 GPU-days -> a few hundred $ one-time. Ongoing uploads are a trickle, CPU keeps up.
- **Total: ~$1,000-1,100/month + a few hundred $ one-time.**

**MID anchor -- ~500 owners x 35 GB ~= 17.5 TB:** R2 ~$260 + box ~EUR120 -> **~$400/mo.**

Still cheap relative to managed face APIs (Rekognition would be per-image on millions of images plus S3 egress), but the storage line at the high end is unavoidable: 50 TB costs what 50 TB costs. **Which tier we target changes the architecture** (single box + pgvector vs multi-box + dedicated vector store + GPU batch), so it is the decision to pin before dispatch.

### Staged deployment: start cheap, split as load arrives (added 2026-12-02)

We do not stand up the full LOW rig on day one. The three concerns scale independently, so we add cost only when load demands it:

- **Serving/control plane** (auth, mint presigned URLs, gallery, progress API): always-on but tiny, because it is never in the byte path. A ~EUR10 box (2-4 GB) handles it indefinitely.
- **Processing** (detect + embed): bursty, not 24/7. This is where on-demand compute wins (below).
- **Vector DB** (pgvector): always-on, RAM grows with vectors. Small early, split out when it grows.

**Stage 0 - launch (a handful of hosts):** one modest box doing everything (serving + on-pod Postgres/pgvector + throttled processing). ~$15-40/mo + R2 storage (which grows with data). Viable because of throttled processing with a progress bar (below).

**Stage 1 - traction:** split the serving box (~EUR10) from the DB (managed Supabase or a bigger DB box) and move processing to on-demand burst workers. ~$80-120/mo.

**Stage 2 - scale / HIGH:** dedicated vector store (Qdrant or big-RAM box) + GPU burst + R2 cold tiering. ~$1k/mo at 50 TB.

**Throttled processing + progress UI (cost lever and a feature).** The pipeline is queue-driven, so we rate-limit the consumer to fit a small box instead of buying a big one. Because the queue depth is known, we surface live progress to the host and guests: total / processed / remaining / percent / ETA ("ingesting 42%, ~15 min left"). This turns the backlog-crunch caveat into a visible progress bar and keeps the always-on box small. The collection row carries ingest counters; a progress endpoint feeds the frontend bar.

**On-demand compute for processing (add later).** Embedding is bursty, so paying for compute 24/7 is waste. A worker autoscaler starts burst workers when queue depth > 0 and stops them when the queue drains (scale-to-zero). Candidates: fly.io Machines or Hetzner Cloud hourly instances for CPU, Runpod/Vast for GPU at the high tier. v1 can simply throttle on the small box; the on-demand burst is a drop-in later optimisation because the queue boundary is already there.

**Hot/cold storage tiering (keep storage and the DB light).** Two separate tierings:
- *Photo bytes (R2):* event photos are hot for the first weeks (everyone finding themselves), then rarely touched. A lifecycle rule transitions objects from R2 Standard (~$0.015/GB/mo) to **R2 Infrequent Access** (~$0.01/GB/mo storage, small retrieval fee) after N days of no access. Cheap long-term retention, which is exactly what hosts want.
- *Vectors (DB):* to keep the always-on DB light, dormant collections' embeddings are archived out of the hot pgvector index (to a cold table or an object dump) and rebuilt on demand if the collection is reactivated. Vector-index RAM is the real ceiling, so this is what bounds the always-on box size.

## 11. Capacity, per-user limits, and retention

### Capacity (REVISED for 2.5-50 TB, see section 10)

Serving is still cheap: R2/CDN serves all image bytes, so the app's per-request work stays tiny regardless of corpus size, and matching is always scoped to one collection so the NN query never scans the whole corpus. The binding constraints at this scale are **vector-index RAM** and **one-time backlog processing**, not request throughput:

- Owners: 100-1000, each with a 25-50 GB collection. Viewers (end users with share links) can be many more, but each is ~2 KB at rest (one reference embedding + match rows) and their search is collection-scoped.
- Vector-index RAM is the real ceiling. ~2M vectors (low tier) fits a 32 GB box; ~37M (high tier) needs ~150-220 GB or a dedicated/quantized vector store. This is the single-box vs multi-box fork.
- One-time backlog: feasible on CPU over hours-to-a-day at the low tier; needs a rented GPU batch (1-5 GPU-days) at the high tier.
- Collection-scoped search keeps every per-viewer query fast (one owner's slice) even when total vectors are in the tens of millions.

Plan capacity around total photo/vector count and the one-time backlog, and pin the scale tier (section 10) because it decides the architecture.

### Per-user limits to set

- Upload: max file size (~25 MB/image), allowed MIME types (jpeg/png/webp/heic, reject the rest), max images per user per day, and rate-limit presigned-URL minting (N/min) so nobody mints thousands of upload URLs.
- Enrol: one reference embedding; allow re-enrol but rate-limit (e.g. 3/day) since each triggers a re-match job.
- Serving: short presigned-GET expiry (~5 min) so links do not leak permanently; rate-limit match/search per session.
- Optional per-user storage quota if users (not just the owner) upload.

### Retention policy (biometric posture, answers risk #1)

- Consent at enrol: explicit opt-in + plain-language notice before the selfie; store consent timestamp + version.
- Raw selfie: embed it, then discard the image immediately. Keep only the vector, not the photo.
- Reference embedding: keep while the account is active; delete on account deletion or consent withdrawal.
- Library face embeddings: derived biometric data too; retain while the photo is in the library; cascade-delete faces + embeddings + match rows when a photo is removed.
- Delete-my-data path: one action wipes the user row, reference embedding, and all match associations within X days. Library photos persist (owned by the library owner), but the user's biometric linkage is gone.
- Auto-purge: inactive accounts after 12-24 months.
- At rest: encrypt embeddings, lock down DB access, audit-log consent + deletion events.

## 12. Tech stack (Go backend)

- **API / control plane: Go** (chi or echo router, `net/http`). Owns login, presigned-URL minting, the gallery/ACL endpoints, and the queue consumer. This is the only thing in the request path and it is deliberately thin.
- **Auth:** JWT sessions (`golang-jwt`) or server-side sessions; gates every route.
- **R2 access:** `aws-sdk-go-v2` S3 client pointed at the R2 endpoint; presigned PUT/GET via the SDK's presign client. R2 is S3-compatible so this is standard.
- **Database:** Postgres + `pgvector`; `pgx` driver; migrations via `goose` or `golang-migrate`; queries via `sqlc` (typed) or plain pgx.
- **Job queue:** v1-simple is a Postgres-backed queue in Go (`river`, pgx-native) so there is no extra moving part; Cloudflare Queues is the alternative when R2 event-driven ingest is wanted. Either way the Go worker consumes and processes.
- **Thumbnails:** `govips` (libvips bindings) for fast WebP thumbnailing at 100 GB scale, EXIF-orientation aware. `disintegration/imaging` is the pure-Go fallback if cgo/libvips is unwanted (slower).
- **Face recognition:** InsightFace (SCRFD + ArcFace). Two routes, decided in P0:
  - *v1 recommended:* a thin **Python InsightFace sidecar** (onnxruntime) the Go worker calls over local gRPC/HTTP. Fastest path to known-good accuracy, since the models and pre/post-processing are battle-tested in Python. Accuracy is a privacy control here, so fidelity wins for v1.
  - *consolidation path:* **`onnxruntime_go`** (yalue bindings) loading the same SCRFD + ArcFace ONNX models, collapsing to one language once P0 locks the accuracy. More glue (manual pre/post-processing), so not the v1 default.
- **Frontend:** React + Vite + TypeScript SPA (needs webcam selfie capture, lazy thumbnail grid, full-res viewer). Server-rendered Go + htmx is a lighter alternative but the webcam enrol flow pushes toward a JS frontend.

## 12b. Supabase vs on-pod Postgres (evaluated 2026-12-02)

Both give us Postgres + pgvector (the vector search is identical, it is pgvector either way). The real difference is managed-ops + batteries vs cost + control.

**Supabase (managed).**
- Pros: no DB ops (backups, upgrades, HA handled); **built-in Auth** that covers our login/claim flow directly, including **anonymous sign-ins that convert to a permanent account** - which maps almost exactly onto our anonymous-viewer -> claim-email/password flow; **Row Level Security** is a natural fit for the ACL ("a viewer can select only their own `viewer_matches` rows"); storage + edge functions if wanted. Fastest path to a working v1 and it deletes a chunk of auth code we would otherwise write.
- Cons: cost climbs with the RAM our vectors need. Base Pro is ~$25/mo but a 2M-vector HNSW index wants a compute add-on (~8-16 GB RAM), realistically ~$60-110/mo at the LOW tier. At the HIGH tier (37M vectors) managed compute gets expensive and we would move the index off Supabase anyway. Less control over pgvector/HNSW tuning and extensions.

**On-pod Postgres (self-managed on our box).**
- Pros: cheapest ($ of the box only), full control over pgvector tuning, resources, extensions; scales by resizing the box; no per-GB DB pricing.
- Cons: we own all DB ops (backups, upgrades, monitoring, HA) and we build Auth + the anonymous/claim flow ourselves. More dev/agent time.

**Recommendation:** **start on Supabase for v1/LOW.** It gives us managed pgvector *plus* Auth with anonymous-to-permanent conversion *plus* RLS for the ACL, which is a large part of this exact product, so it buys real build speed for a modest premium. Keep the vector store behind an interface (it is pgvector on both sides, so this is cheap) so that at the HIGH tier we can move the index to a dedicated big-RAM box or Qdrant/Milvus if managed-compute cost justifies it. This is the same "start LOW, architect for HIGH" posture: Supabase early for speed, swappable later for cost at scale. If we would rather trade dev time for a lower bill from day one, on-pod Postgres on the Stage-0 box is the alternative.

## 12a. Design, landing page, and component libraries

Preflight per our build-nothing-we-can-borrow rule: the UI here is solved problems, so we assemble free, well-maintained libraries rather than hand-rolling. Stack:

- **Component base: shadcn/ui** (Radix primitives + Tailwind, MIT, copy-in so we own the code) for dialogs, buttons, forms, toasts, tabs, dropdowns. **Tailwind CSS** for styling, **lucide** icons, **tweakcn** or shadcn themes for a palette.
- **Huge uploads: Uppy** with `@uppy/aws-s3` multipart + resumable. This is the right tool for 25-50 GB contributions over flaky connections: chunked multipart straight to R2's presigned endpoints, pause/resume, progress UI, retries. Do not hand-write a large-file uploader. (`react-dropzone` is the lightweight fallback for small uploads only.)
- **Selfie capture: `react-webcam`** for in-browser camera capture + a basic liveness gesture, which is also our mitigation for the impersonation attack (camera, not arbitrary file upload).
- **Photo grid + viewer: `react-photo-album`** (justified/masonry thumbnail grid, lazy load) + **`yet-another-react-lightbox`** for the full-resolution viewer on click.
- **Forms/validation: `react-hook-form` + `zod`** (consent form, claim-account form, event settings).
- **Landing flourish (optional): Magic UI / Aceternity UI** free blocks for hero animation, used sparingly.
- **Build/host:** Vite + React + TS + Tailwind + shadcn, deployed on Cloudflare Pages (free static hosting, same edge as R2).

**Landing page outline:** hero ("Find your photos from any event, instantly") + primary CTA (create an event / open a collection); how-it-works in three steps (host shares a link or QR -> you upload a selfie -> you see the photos you are in); a party-mode highlight (everyone uploads, everyone finds themselves); a privacy/consent panel (what we store, that raw selfies are discarded, delete-my-data); secondary CTA; footer. Static, fast, SEO-friendly, no auth to view.

Design is a tracked phase (slotted into P1/P3), and `design` is one of the planned-but-unbuilt BetterSaaS agents, so for now main/dev assemble these libraries rather than routing to a design agent.

## 13. Skills to use (per phase)

Tagging the skill each step should load, per our LLD-enforcement rule.

- **TRD / architecture:** `prd-trd-architect` (entity + sequence diagrams, approaches with pros/cons), `lld-design` before writing code on each feature.
- **P0 accuracy spike:** `spike` (throwaway prototype, verdict), `go-engineering` for any harness.
- **Go backend (P1-P4):** `go-engineering` (idiomatic Go, table-driven testify tests, `httptest` fakes, cobra). `concise-why-comments` when commenting.
- **Postgres + pgvector tests:** `mock-db` (Testcontainers portion applies to Go via `testcontainers-go`; PGlite is TS-only, so not used on the Go side).
- **Frontend (gallery):** `frontend-testing` (Vitest + Testing Library + user-event + Playwright E2E + axe a11y), `property-testing` (fast-check on Vitest) for frontend invariants.
- **Formal modelling:** `formal-testing` (FizzBee) to model the ingest, ACL, and consent/retention state machines and prove safety/liveness; its invariants feed the property tests.
- **Wiring it together:** `betterapp-testing` (the test pyramid: unit -> property -> integration -> E2E + FizzBee, FE/BE split, CI, invariant map).

Honest mapping: the Vitest-based skills (`property-testing`, `frontend-testing`, `vitest-unit`) are for the TypeScript frontend. The Go backend uses `go-engineering` for unit tests, Go-native property testing (`pgregory.net/rapid` or `testing/quick`), and `testcontainers-go` for integration. We do not run fast-check against Go.

## 14. Test strategy

The one invariant that gets coverage at every layer, because violating it is the core privacy failure: **a user is only ever served object keys that appear in their own `viewer_matches` rows.** A false positive here is not cosmetic, it shows a stranger someone's private photos.

**Unit (Go, testify, table-driven):**
- Presigned PUT URL is scoped to exactly one key, carries the right expiry, and rejects oversize / wrong-MIME requests.
- ACL query builder: the "my images" query can only ever return keys joined through the caller's match rows.
- Matching logic: threshold boundary behaviour, borderline -> confirmation-required.
- Dedupe: multiple matching faces in one image collapse to one image in the result set.
- Rate limiters (mint/min, enrol/day, search/session) never exceed their cap.
- Thumbnail sizing: longest-edge target, aspect ratio preserved, EXIF orientation respected.
- Consent state transitions; auth: expired/invalid JWT rejected.

**Property (Go, `rapid`):**
- For any random set of faces/images, the rendered image set is exactly the dedup'd set of images containing a matched face, never a superset (the ACL invariant).
- Rate limiter never admits more than N in a window, for any arrival pattern.
- Embedding handling: any detected face yields a 512-d, L2-normalised vector.

**Integration (`testcontainers-go` + real Postgres + pgvector):**
- NN search returns the known-person faces above threshold and excludes a stranger selfie.
- Cascade delete: removing a photo wipes its faces + embeddings + match rows; removing a user wipes the reference embedding + match rows within policy.
- Migrations apply cleanly; HNSW index is used by the query plan.
- Queue: at-least-once with idempotent processing (reprocessing the same key does not duplicate faces), dead-letter on repeated failure, resume after a crash mid-batch.

**E2E (Playwright, frontend-testing):**
- Login -> enrol selfie -> see only my photos; thumbnails load first, full-res only on click.
- An unauthorised or non-matched user sees nothing; a guessed/pasted object URL fails (ACL holds at the byte level).

**Formal (FizzBee, formal-testing):**
- Model the ingest pipeline, the ACL, and the consent/retention lifecycle as state machines. Prove safety (no user is ever served a non-matched image; deleted biometric data never resurfaces) and liveness (every accepted upload is eventually processed or dead-lettered). The proven invariants become the property-test oracles above.

**CI:** unit + property + Go-vet + golangci-lint on every PR; integration (Testcontainers) and E2E on the merge gate. Dev raises PRs, never self-merges.

## 15. Upload velocity and quota enforcement

Architecture-specific challenge: bytes go browser -> R2 directly, so our server is never in the byte path and cannot meter data there. Enforcement therefore happens at the control plane (mint time) and is reconciled against R2's ground truth. We never trust the client's declared size alone.

**Core model: reserve -> cap at R2 -> reconcile.**

1. **Mint-time reservation.** Every upload begins with a call to the mint endpoint. Before issuing a URL the server checks the user's rolling counters and reserves the declared size as a pending debit, so concurrent requests cannot each slip under the cap. The mint endpoint itself is rate-limited (requests/min) and applies an account-age tier.
2. **Cryptographic per-object cap at R2.** Use a **presigned POST with a `content-length-range` condition**, not a plain presigned PUT. R2 then rejects any object outside the signed size range itself. Because we are not in the byte path, the hard per-file cap is pushed down to R2 where it is enforced cryptographically, not left to client good behaviour. (If a PUT flow is preferred, sign a fixed `Content-Length`; POST with a range is the more robust default.)
3. **Reconcile against truth.** The R2 object-created event carries the real object size. The queue consumer trues-up the ledger from that actual value, releases the reservation, and expires reservations that were minted but never used. Real usage disagreeing with the authorized amount is the throttle signal.

**Velocity windows (the velocity checks).**
- Multiple rolling windows enforced together: per-minute, per-hour, per-day, and lifetime total, on both bytes and object count (e.g. 50 files/min, 2 GB/hour, 10 GB/day, 50 GB lifetime).
- New-account ramp: fresh accounts get tight caps that widen with age and good standing, since abuse comes from throwaway accounts (same caution as young social accounts).
- Concurrency cap: max N in-flight reservations per user, so nobody fans out thousands of parallel uploads.
- Counters live in Postgres (token-bucket / fixed-window rows) for v1. Redis is the classic choice but is a second service, so add it only if contention on the one box demands it.

**Abuse specifics.**
- Content-hash dedup: reject a re-upload of identical bytes (also saves storage).
- Magic-byte validation in the worker: a non-decodable / disguised file is deleted and counts against a bad-upload strike counter; repeated strikes throttle or ban the account.
- Global cost alarm on total bucket size so a runaway cannot quietly bankrupt the bucket.

Tested per section 14: rate limiters never exceed cap (unit + property, any arrival pattern), reservation release/expiry and reconcile-from-event (integration), and the ledger-never-admits-more-than-N invariant (property).

## 16. Pricing, predicted MRR, and breakeven

**Who pays:** the hosts/owners (event photographers, studios, party and conference organisers). **Viewers/guests are free**, they just find their own photos; that is the viral loop (every guest is exposed to the product and becomes a potential host). Payment stack reuses ours: **Dodo Payments** (subscriptions + one-time), **Resend** (share-link and "your photos are ready" emails), **PostHog** (funnel analytics).

**Pricing ladder (host-pays, illustrative, validate at launch). Storage is generous because hosts want photos kept for years:**
- **Free** - 1 event, 2 GB / ~500 photos, 90-day retention, branded. Funnel, not revenue.
- **Starter - $19/mo** (or **$29 one-time per event**) - 25 GB, party mode, **1 year retention included**, unbranded.
- **Pro - $49/mo** - 100 GB, multiple events, full-res downloads, priority processing, custom subdomain, **1 year included**.
- **Studio - $129/mo** - 500 GB, white-label, team seats, API, **2 years included**.

The per-event one-time option matters: a wedding photographer who runs 4 events/year will not subscribe monthly, so a $29/event unlock captures them.

**Retention and storage topups (generous by design).** Each plan includes a free retention window (1-2 years). After it, we do not delete by default: photos transition to cold storage (R2 Infrequent Access, see section 10) and the host keeps them for a small topup rather than losing them.
- Extra storage topup: ~**$3/mo per 100 GB** (= $0.03/GB; our hot cost is ~$0.015, cold ~$0.01, so ~50-70% margin while feeling cheap to the host).
- Long-term archive (post-included-window): ~**$1/mo per 100 GB** on cold storage, read-mostly. "1 year free, then a dollar a month to keep your event alive forever" is an easy yes and still profitable because cold storage is ~$0.01/GB.
- A 30-day grace + export option before anything is ever removed, so we never surprise-delete someone's memories.

This is only possible cheaply because of the hot/cold tiering: the long tail of old events sits in Infrequent Access at ~$0.01/GB/mo, and their vectors are archived out of the hot index, so dormant collections cost almost nothing to keep.

**Unit economics.** Our cost per owner at the LOW tier is tiny: 25 GB storage = ~$0.38/mo on R2, plus a sliver of amortised box and one-time compute, call it ~$1/owner/mo. So a Pro host at $49 is ~$46 gross after ~$1 infra and ~$2.50 Dodo fee: **~90-94% gross margin**, standard healthy SaaS. Viewers being free costs almost nothing because their per-head data is ~2 KB and serving is edge-cached.

**Breakeven (operational/infra).** LOW-tier fixed opex is ~$110/mo infra + ~$20/mo tooling baseline = **~$130/mo**. At a blended paid ARPU of ~$38 (assuming a 55/35/10 split across Starter/Pro/Studio), breakeven is **~4 paying hosts**. On the per-event path, ~5 events/month covers it. That is the headline: because guests are free and hosts pay, the whole LOW build pays for itself at a handful of paying hosts.

**Predicted MRR (at the LOW ceiling of ~100 owners on the platform):**
- Conservative (30% of owners paid): ~30 x $38 = **~$1,140 MRR**.
- Base (50% paid): ~50 x $38 = **~$1,900 MRR**.
- Full-paid ceiling (100 paid): ~**$3,800 MRR**.
- At the HIGH tier later (~1000 owners, same assumptions): **~$19k MRR** against ~$1k/mo infra, ~95% gross margin.

**Honest caveats (not optimistic math):** the 30-50% conversion and ~$38 ARPU are *assumptions*, not measured, real numbers only come from launch. This breakeven is operational (infra + tooling); it deliberately excludes our build/dev time and any marketing spend/CAC, which are not modelled here. So "breakeven at ~4 hosts" means the servers pay for themselves, not that the business is profitable after acquisition cost. Pricing should be pressure-tested against comparables (Waldo Photos, PhotoDay, POW) before launch.

## 18. Frontend: design system (Design OS stage 2)

Built with the **Design OS** process (buildermethods/design-os): Product Planning -> **Design System** -> Section Design -> Export. The Plan above is the Product Planning stage; this is the Design System stage (colours, typography, tokens, application shell). Section Design and Export come next. In the visual page this lives under the **Frontend** tab -> **Design System** sub-tab.

**Anti-slop rebuild (2026-12-02).** The first draft was AI slop (clone indigo->fuchsia, slate-grey everything, gradient blobs, Inter-only). Rebuilt on the **unslop** craft protocol (avivgerz-hue/unslop: 72 rules across 7 pillars, colour / type / layout / surface / copy / interaction / tokens) and now offers **multiple archetype directions** instead of one generic look. Dev installs unslop as an Agent Skill and gates CI at `--fail-under 95` on the chosen preset.

**Brand & tone.** An event-photo product used by guests on phones, often at night. The photographs must be the only loud thing on screen, so the chrome recedes: restrained surfaces, one intentional accent (never a gradient), real type pairings, aligned numerals. Trustworthy over flashy.

**Direction: SELECTED Celebration (2026-12-02).** Gyanesh wants the theme celebratory to begin with. The other four are documented alternates (Gallery Noir is the sober pro/photographer mode).

**Direction options (preview in the Frontend tab):**
- **Celebration** (*SELECTED*, festive): warm base `#FFF7F0`, raspberry primary `#E23E6B`, confetti pops gold `#F2B705` + teal `#17B6A8`, ink `#1E1726`, hairline `#EADFD6`; characterful display (Clash Display / Space Grotesk) + grotesk body. Un-slopped: solid confetti pops, never gradients/glows; AA contrast; photos still lead. Dark festive variant for night events.
- **Gallery Noir** (linear-precision, sober alternate): obsidian canvas `#08090A`, surface `#16181B`, luminance hairline `#24282E`, single amber accent `#E0A33E`; Sohne/Inter tight tracking, tabular-nums; elevation via borders. Photos glow on near-black.
- **Album Editorial** (warm-editorial): paper `#F6F1E7`, ink `#1F1B16`, hairline `#D8CFBE`, clay accent `#B5553B`; Fraunces/Source Serif display + Inter body, generous measure. A printed wedding album on screen.
- **Field Orange** (teenage-engineering): canvas `#ECEBE6`, ink/border `#141414`, international orange `#FF4F00`, signal yellow `#FFD400`; monospace uppercase labels + grotesk body, square corners, hard borders. Tactile, memorable, great for party mode.
- **Studio Mono** (vercel-monochrome): canvas `#0A0A0A`, surface `#141414`, border `#2A2A2A`, text `#FAFAFA`, no brand hue, status colour only. Maximum deference to the photos.

Each archetype ships full surface hierarchy, light/dark companions, type scale/weights, spacing rhythm, radii, elevation, and motion. Tokens map to shadcn/ui CSS variables and export via unslop (Tailwind v4 `@theme`, CSS vars, or W3C JSON).

**Mockups.** Celebration-theme mockups of the key screens (guest landing, selfie capture, results grid + lightbox, host dashboard) are in the Frontend tab -> Mockups sub-tab, hand-built to the unslop 7-pillar rules.

**unslop activation status (2026-12-02).** The `unslop` MCP is registered in the gateway config and the package is smoke-tested (v2.1.2), but the running gateway is an unmanaged container/tini-supervised process, so `openclaw gateway restart` did not recycle it; unslop is NOT live yet. It activates on the next genuine gateway/container recycle (Gyanesh's call), after which the automated `unslop_audit` / A+ (>=95) gate can run against the mockups and the built FE. TOOLS.md for main/pm/dev documents using it for all FE work.

**Typography.** Real pairings per archetype (serif/grotesk or mono/grotesk), not Inter-everywhere; tabular-nums for counts, tracked uppercase labels; capped reading measure (~60ch).

**Tokens.** Spacing on a 4-base (4/8/16/24/32/48); radius sm 6 / md 10 / lg 14 / full; elevation subtle-for-cards, raised-for-dialogs (dark mode leans on borders + surface steps over shadow); motion 150 ms for hover/press, 250 ms for dialogs, honour `prefers-reduced-motion`.

**Application shell (two shells, two users).** Host: desktop dashboard, left sidebar (Collections, Events, Billing, Settings) + top bar (account, create-event CTA) + collection grid with ingest progress bars. Guest: mobile-first full-bleed flow, open link/QR -> consent + selfie -> your-photos grid -> tap to lightbox -> claim account, thumb-first with a sticky CTA.

**Component inventory.** shadcn/ui primitives (Button, Dialog, Sheet, Tabs, Form, Input, Toast, DropdownMenu, Avatar, Progress, Badge) + lucide icons; photo/capture via Uppy, react-webcam, react-photo-album, yet-another-react-lightbox (section 12a); patterns: ingest progress bar, consent sheet, event join (code/QR), claim-account dialog, skeleton/empty states.

**Next in the Design OS flow:** Section Design (per-screen specs + sample data for host dashboard, upload/ingest view, guest selfie flow, results gallery), then Export (a handoff package of themed components for dev).

## 19. Low-Level Design (LLD)

The sections above are the HLD: the *what* and the *how at the box level*. This is the LLD: the *how at the code level*, detailed enough that writing P1-P3 is transcription, not invention. It names every package, interface, struct, sentinel error, flow call-order, HTTP contract, and the per-package test list. Vocabulary matches sections 3e, 4, and 15 exactly (collection, viewer, `viewer_matches`, `r2_key`, reserve/cap/reconcile). Scope: the Go control plane + worker + the Python embedder contract for v1/LOW (Supabase Postgres + R2 + single box, section 3a/10). Auth is behind an interface so Supabase GoTrue (section 12b) drops in without touching the flows. Approve this before dev writes code.

### 19.1 Package layout

One Go module, two binaries off a shared `internal` tree. Interfaces are defined in the package that *consumes* them (Go idiom), not in a central `interfaces.go`.

```
cmd/api/main.go        wires config -> store -> r2 -> embedder client -> queue -> chi server
cmd/worker/main.go     same wiring minus the HTTP server; runs the river consumer
internal/config        Config struct, Load() from env (no secrets in code, section 2 policy)
internal/domain        pure types + sentinel errors, zero deps (Collection, Image, Face, Viewer, User, ViewerMatch, Embedding, BoundingBox)
internal/httpapi       chi router, handlers, middleware (RequireSession, RateLimit, Recover); maps domain errors -> HTTP status
internal/auth          SessionStore impl: owner login (argon2id), anonymous viewer sessions, claim-later migration
internal/collections   CreateCollection, CreateEvent, Join, share/join-code logic
internal/uploads       CreateIntent (presign PUT), Reconcile (R2 event / done-ping -> enqueue)
internal/gallery       ListMyPhotos (ACL query + batch presign GET), GetOriginal (single presign)
internal/matching      Search (pgvector NN, threshold, dedupe-to-image, borderline flag)
internal/ingest        worker job: pull object -> thumbnail -> detect+embed -> persist faces -> bump counters
internal/thumbs        govips thumbnailer (320px longest-edge WebP, EXIF-aware)
internal/storage       R2 adapter: BlobStore impl over aws-sdk-go-v2 (presign PUT/GET, Head, Get)
internal/embed         FaceEngine impl: HTTP/gRPC client to the Python InsightFace sidecar
internal/vector        VectorIndex impl: pgvector (swappable to Qdrant at HIGH tier, section 10)
internal/quota         QuotaLedger: reserve -> cap -> reconcile over Postgres rows (section 15)
internal/ratelimit     RateLimiter: fixed-window / token-bucket rows in Postgres
internal/store         Repository: all SQL via sqlc-generated queries + pgx pool
internal/queue         Queue iface + river binding (Enqueue, consumer registration)
db/migrations          goose SQL migrations (one per section-4 table + indexes)
```

### 19.2 Core types and sentinel errors (`internal/domain`)

Types come from the section-4 nouns. IDs are `uuid.UUID`. Embeddings are fixed-length.

```go
type Embedding [512]float32 // L2-normalised at embed time; see embedder contract

type BoundingBox struct{ X, Y, W, H int }

type CollectionMode string
const (
    ModePrivate CollectionMode = "private"
    ModeEvent   CollectionMode = "event"
)

type ImageStatus string
const (
    StatusPending  ImageStatus = "pending"  // row written, bytes not yet in R2
    StatusUploaded ImageStatus = "uploaded" // R2 confirmed, not yet processed
    StatusVisible  ImageStatus = "visible"  // processed; faces embedded
    StatusRejected ImageStatus = "rejected" // bad MIME / oversize / NSFW hold
)

type Collection struct {
    ID               uuid.UUID
    OwnerUserID      uuid.UUID
    ShareToken       string         // unguessable, entry point
    Mode             CollectionMode
    JoinCode         string         // event mode only, short + human
    ContributionsOpen bool
    Moderation       string         // "open" | "approve_first"
    MaxEventBytes    int64
    Title            string
    CreatedAt        time.Time
}

type Image struct {
    ID            uuid.UUID
    CollectionID  uuid.UUID
    UploadedBy    uuid.UUID // viewer_id or user_id
    Status        ImageStatus
    R2KeyOriginal string
    R2KeyThumb    string
    ContentHash   string
    DeclaredSize  int64
    RealSize      int64
    Width, Height int
    UploadedAt    time.Time
}

type Face struct {
    ID           uuid.UUID
    ImageID      uuid.UUID
    CollectionID uuid.UUID // denormalised for scoped search (section 4)
    Box          BoundingBox
    Embedding    Embedding
    Quality      float32
}

type Viewer struct {
    ID               uuid.UUID
    AnonSessionToken string
    CollectionID     uuid.UUID
    Reference        *Embedding // nil until selfie enrolled
    ClaimedUserID    *uuid.UUID
    ConsentAt        *time.Time
    ConsentVersion   string
}

type ViewerMatch struct {
    ViewerID     uuid.UUID
    CollectionID uuid.UUID
    ImageID      uuid.UUID
    Score        float32
    Confirmed    bool // false until one-tap confirm on borderline (section 5)
}
```

Sentinel errors (one per failure mode mapped in 19.5/19.6):

```go
var (
    ErrUnauthorized   = errors.New("unauthorized")     // no/expired session
    ErrForbidden      = errors.New("forbidden")        // valid session, not allowed on this collection
    ErrNotFound       = errors.New("not found")
    ErrConsentMissing = errors.New("consent required") // selfie before consent recorded
    ErrQuotaExceeded  = errors.New("quota exceeded")   // byte/photo budget hit
    ErrRateLimited    = errors.New("rate limited")     // window cap hit
    ErrOversize       = errors.New("object too large") // declared > per-file cap
    ErrUnsupported    = errors.New("unsupported media")// MIME not in allow-list
    ErrDuplicate      = errors.New("duplicate content")// content-hash already present
    ErrConflict       = errors.New("conflict")         // optimistic/version clash
)
```

### 19.3 Interfaces (defined at point of consumption)

```go
// internal/storage consumer: uploads, gallery
type BlobStore interface {
    PresignPut(ctx context.Context, key, contentType string, maxBytes int64, ttl time.Duration) (url string, headers map[string]string, err error)
    PresignGet(ctx context.Context, key string, ttl time.Duration) (string, error)
    Head(ctx context.Context, key string) (size int64, etag string, err error)
    Get(ctx context.Context, key string) (io.ReadCloser, error) // worker pull, free egress
}

// internal/faceengine consumer: ingest
type FaceEngine interface {
    DetectAndEmbed(ctx context.Context, img []byte) ([]DetectedFace, error)
}
type DetectedFace struct {
    Box       BoundingBox
    Embedding domain.Embedding
    Quality   float32
}

// internal/vector consumer: matching, ingest
type VectorIndex interface {
    Upsert(ctx context.Context, faces []domain.Face) error
    Search(ctx context.Context, collectionID uuid.UUID, q domain.Embedding, k int, maxCosineDist float32) ([]Candidate, error)
}
type Candidate struct {
    FaceID  uuid.UUID
    ImageID uuid.UUID
    Dist    float32 // cosine distance; score = 1 - dist
}

// internal/auth consumer: httpapi middleware
type SessionStore interface {
    FromRequest(r *http.Request) (Principal, error) // ErrUnauthorized if none/expired
    IssueOwner(ctx context.Context, userID uuid.UUID) (token string, err error)
    IssueAnon(ctx context.Context, collectionID uuid.UUID) (token string, viewerID uuid.UUID, err error)
}
type Principal struct {
    UserID   *uuid.UUID
    ViewerID *uuid.UUID
    Collection uuid.UUID // bound collection for anon viewers
}

// internal/quota consumer: uploads
type QuotaLedger interface {
    Reserve(ctx context.Context, subject uuid.UUID, collectionID uuid.UUID, bytes int64) error // ErrQuotaExceeded
    Commit(ctx context.Context, reservationID uuid.UUID, realBytes int64) error                 // trues-up on reconcile
    Expire(ctx context.Context, olderThan time.Duration) (int, error)                           // sweep unused
}

// internal/ratelimit consumer: httpapi middleware, uploads
type RateLimiter interface {
    Allow(ctx context.Context, key string, limit int, window time.Duration) (bool, error)
}

// internal/queue consumer: uploads (producer), ingest (consumer)
type Queue interface {
    Enqueue(ctx context.Context, job IngestJob) error
}
type IngestJob struct{ ImageID, CollectionID uuid.UUID; R2Key string }
```

`Store` (in `internal/store`) is the concrete repository, not an interface at v1 (single Postgres, no second impl); its methods are grouped per entity: `InsertImage`, `MarkUploaded`, `GetImageByKey`, `InsertFaces`, `InsertViewer`, `SetViewerReference`, `InsertMatches`, `ListMatchedImages`, `MigrateViewerToUser`, `BumpIngestCounters`, `GetProgress`. Each is a thin sqlc call.

### 19.4 Flow functions and call order

The call order is the heart of the LLD. Each is traceable top to bottom without reading code.

**F1. CreateUploadIntent** (`uploads`): `POST /uploads/intent` -> handler -> `Service.CreateIntent(ctx, p Principal, req IntentReq) (IntentResp, error)`.
1. `authz(p, req.CollectionID)`: owner in private mode, or joined participant in event mode; else `ErrForbidden`.
2. `ratelimit.Allow("mint:"+subject, N, time.Minute)`; else `ErrRateLimited`.
3. validate `req.ContentType` in allow-list (`ErrUnsupported`) and `req.DeclaredSize <= maxFileBytes` (`ErrOversize`).
4. `quota.Reserve(ctx, subject, collectionID, req.DeclaredSize)`; else `ErrQuotaExceeded`.
5. generate key `originals/<collection_id>/<uuid>.<ext>` (server-authored, section 3e step 3).
6. `store.InsertImage{status: pending, r2_key_original: key, declared_size, content_hash}` **before** any bytes (section 3e step 4).
7. `storage.PresignPut(key, contentType, maxFileBytes, 5*time.Minute)` -> presigned POST with `content-length-range` (section 15 step 2).
8. return `{image_id, url, fields}`.

**F2. ReconcileUpload** (`uploads`): R2 event consumer *or* `POST /uploads/:id/done`.
1. `store.GetImageByKey(key)`; if missing -> orphan, log + drop.
2. `storage.Head(key)` -> real size + etag.
3. `quota.Commit(reservationID, realSize)` (trues-up, section 15 step 3).
4. `store.MarkUploaded(imageID, realSize, etag)` (status pending -> uploaded); idempotent on re-delivery (skip if already uploaded).
5. `queue.Enqueue(IngestJob{imageID, collectionID, key})`.

**F3. IngestJob** (`ingest`): river consumer, idempotent on `image_id`.
1. `store.GetImage(imageID)`; if status==visible -> already processed, return nil (at-least-once dedupe).
2. `storage.Get(key)` -> bytes (free egress).
3. magic-byte validate; on failure `store.SetStatus(rejected)` + strike counter, return (no retry).
4. content-hash dedupe: if hash already `visible` in collection -> `store.SetStatus(rejected)`, return `ErrDuplicate` handled as terminal.
5. `thumbs.Make(bytes)` -> webp; `storage.PutThumb(thumbKey, webp)`; `store.SetThumbKey`.
6. `embed.DetectAndEmbed(ctx, bytes)` -> `[]DetectedFace`.
7. `store.InsertFaces(faces carrying collection_id)` and `vector.Upsert(faces)` in one tx.
8. `store.SetStatus(visible)` + `store.BumpIngestCounters(collectionID, processed+1)`.
9. retry policy: steps 2/5/6 are retryable (network/sidecar); 3/4 are terminal; river dead-letters after 5 attempts.

**F4. EnrolSelfieAndMatch** (`matching`): `POST /collections/:id/selfie`.
1. `authz`: valid anon viewer or user bound to this collection.
2. require `viewer.ConsentAt != nil`; else `ErrConsentMissing` (consent recorded at F0 join, section 3b step 2).
3. `ratelimit.Allow("selfie:"+collectionID.String()+":"+clientIP, 3, 24*time.Hour)`; else `ErrRateLimited`. Key is per-collection+IP (not per-viewer): a per-viewer key would not block an attacker creating throwaway anonymous viewers to probe the same collection. Aligns with section 3b and resolved #14.
4. `embed.DetectAndEmbed(selfieBytes)`; take the highest-quality single face; discard the selfie bytes immediately (section 11 retention).
5. `store.SetViewerReference(viewerID, emb)` (keep vector, not photo).
6. `vector.Search(ctx, collectionID, emb, k=500, maxCosineDist=tuned)` **scoped to collection_id** (section 4).
7. partition candidates: `score >= strict` -> auto-match; `borderline <= score < strict` -> `confirmed=false` pending one-tap (section 5 default posture).
8. dedupe candidates to distinct `image_id` (one image with two matching faces collapses to one).
9. `store.InsertMatches(viewer_matches rows)`.
10. return `{matched: count, needs_confirm: [...]}` (no URLs yet; gallery call mints them).

*Re-enrol:* a viewer calling `POST /collections/:id/selfie` again (up to the per-collection+IP rate limit at step 3) overwrites `reference_embedding` (step 5) and re-runs the synchronous match (steps 6-9) against the current collection. This covers re-enrol. The separate background re-match job (§7 P4) handles the other direction: new images added after the viewer already enrolled. That job is queue-triggered by F3 step 8 (`BumpIngestCounters`) when enrolled viewers exist, not by a user-facing route.

**F5. ListMyPhotos** (`gallery`): `GET /collections/:id/my-photos?cursor=`.
1. `authz` viewer/user on this collection.
2. `store.ListMatchedImages(viewerID, collectionID, cursor, pageSize=60)` -> `[]Image` **(this query is the ACL gate; it only returns images joined through the caller's `viewer_matches` rows; confirmed=true only)**.
3. for each image: `storage.PresignGet(r2_key_thumb, 5*time.Minute)` (local HMAC, no R2 round-trip, section 3e step 5).
4. return `{photos: [{image_id, thumb_url}], next_cursor}`. Never the bucket, never raw keys, never a credential.

**F6. GetOriginal** (`gallery`): `GET /images/:id/original`.
1. `authz` + verify the image is in the caller's match set (re-check `viewer_matches`, do not trust the id).
2. `storage.PresignGet(r2_key_original, 5*time.Minute)`; return `{url}`. Minted on demand, one object (section 3e step 7).

**F7. ClaimAccount** (`auth`): `POST /collections/:id/claim`.
1. load anon viewer from session; else `ErrUnauthorized`.
2. `store.UpsertUser(email, argon2id(password))`; on existing email, attach after password check.
3. `store.MigrateViewerToUser(viewerID, userID)`: move reference embedding + `viewer_matches` rows onto the user (section 3b step 4), in one tx.
4. `auth.IssueOwner(userID)` -> set durable session cookie.

**F8. Progress** (`collections`): `GET /collections/:id/progress`.
1. `authz` owner (or any joined participant for the shared bar).
2. `store.GetProgress(collectionID)` -> `{total, processed, remaining, percent, eta_seconds}` from the ingest counters (section 10 throttled-processing feature).

### 19.5 R2 adapter (`internal/storage`)

`aws-sdk-go-v2` S3 client with `BaseEndpoint = https://<account>.r2.cloudflarestorage.com`, `region=auto`, path-style off. Credentials from config (Bitwarden-sourced, never in code).

Operation table:

| Method | SDK call | Notes |
|---|---|---|
| `PresignPut` | `s3.PresignPostObject` with `content-length-range` condition | cryptographic size cap (section 15 step 2); fixed `Content-Type` condition |
| `PresignGet` | `presignClient.PresignGetObject`, `WithExpires(ttl)` | local SigV4 HMAC, microseconds, no call to R2 |
| `Head` | `s3.HeadObject` | real size + etag for reconcile |
| `Get` | `s3.GetObject` | worker pull, egress free on R2 |

Error mapping (R2/S3 error -> sentinel):
- `NoSuchKey` / 404 -> `domain.ErrNotFound`
- 403 `AccessDenied` (clock skew / bad sig) -> wrapped, retryable once then surfaced as 502
- 400 `EntityTooLarge` on POST -> `domain.ErrOversize` (should be pre-caught at F1 step 3, this is defence in depth)
- 429 / `SlowDown` -> `domain.ErrRateLimited`, backoff in worker
- context deadline / dial error -> retryable in `IngestJob`; never terminal

### 19.6 Python InsightFace sidecar contract (`internal/embed`)

v1 route (section 12): thin Python sidecar over local HTTP on `127.0.0.1:9000`, onnxruntime + SCRFD + ArcFace `buffalo_l`. The Go client is the `FaceEngine` impl.

Request `POST /embed` (`multipart/form-data`, field `image` = raw bytes) ->
```json
{ "faces": [ { "box": [x,y,w,h], "embedding": [512 floats, L2-normalised], "quality": 0.0-1.0 } ] }
```
Rules:
- empty `faces` is a valid response (no face found), not an error; `IngestJob` writes zero faces and marks visible.
- the sidecar L2-normalises so `vector.Search` uses cosine distance directly.
- client timeout 10s, 2 retries with backoff on 5xx/dial (model warmup); 4xx (undecodable image) -> terminal, caller rejects the image.

Error mapping:
- 200 empty faces -> `nil, []` (no error)
- 422 undecodable -> `ErrUnsupported`
- 5xx / timeout -> retryable error
- consolidation path (`onnxruntime_go`, section 12) implements the same `FaceEngine` interface; swapping it touches only `internal/embed`.

### 19.7 pgvector query (`internal/vector`)

HNSW index, cosine ops, collection-scoped (section 4):
```sql
CREATE INDEX faces_embedding_hnsw ON faces USING hnsw (embedding vector_cosine_ops);
-- Search:
SELECT id AS face_id, image_id, (embedding <=> $1) AS dist
FROM faces
WHERE collection_id = $2 AND (embedding <=> $1) <= $3
ORDER BY embedding <=> $1
LIMIT $4;
```
`<=>` is cosine distance. `$3 = maxCosineDist` (= `1 - strictThreshold`). The `collection_id` predicate must be an indexed filter so the scan stays on one owner's slice; verify the plan uses it (integration test 19.9). At HIGH tier this package is reimplemented against Qdrant with the same `VectorIndex` signature.

### 19.8 HTTP surface and error-to-status mapping (`internal/httpapi`)

chi router. Middleware order: `Recover` -> `RequestID` -> `RateLimit(global)` -> `RequireSession` (per-route). One central `writeError(w, err)` maps sentinels:

| Sentinel | HTTP |
|---|---|
| `ErrUnauthorized` | 401 |
| `ErrForbidden` | 403 |
| `ErrNotFound` | 404 |
| `ErrConsentMissing` | 409 (body names the consent step) |
| `ErrQuotaExceeded` | 402 (payment/limit) |
| `ErrRateLimited` | 429 + `Retry-After` |
| `ErrOversize` / `ErrUnsupported` | 415 / 413 |
| `ErrDuplicate` | 409 |
| default | 500, logged with request id |

Routes: `POST /auth/login`, `POST /collections`, `GET /c/:share_token` (anon session + consent entry; no auth required), `POST /collections/:id/join`, `POST /collections/:id/claim`, `POST /uploads/intent`, `POST /uploads/:id/done`, `POST /collections/:id/selfie`, `GET /collections/:id/my-photos`, `GET /images/:id/original`, `GET /collections/:id/progress`, `DELETE /collections/:id/images/:image_id` (host only; moderation remove-photo), `DELETE /collections/:id/participants/:viewer_id` (host only; moderation remove-participant), `POST /collections/:id/images/:image_id/approve` (host only; approve_first mode; no-op in open mode).

### 19.9 Test list, per package

The one invariant covered at every layer (section 14): *a caller is only ever served object keys that appear in their own confirmed `viewer_matches` rows.*

`internal/uploads` (unit, testify):
- `TestCreateIntent_RejectsWrongMIME` asserts `ErrUnsupported`, no row written, no reservation.
- `TestCreateIntent_RejectsOversize` asserts `ErrOversize` before presign.
- `TestCreateIntent_WritesPendingRowBeforePresign` asserts the `images` row exists with the server-authored key prior to URL return.
- `TestCreateIntent_ReservesBeforeURL` asserts `quota.Reserve` called before `PresignPut`.
- `TestReconcile_IdempotentOnRedelivery` asserts a second done-event does not re-enqueue.

`internal/gallery` (unit):
- `TestListMyPhotos_OnlyMatchedKeys` asserts the query returns exactly the caller's confirmed-match image keys, never a superset.
- `TestGetOriginal_RechecksMatchSet` asserts a non-matched `image_id` yields `ErrForbidden` even with a valid session.

`internal/matching` (unit + integration):
- `TestSearch_ThresholdBoundary` asserts strict/borderline/below partition.
- `TestSearch_DedupesToImage` asserts two matching faces in one image collapse to one result.
- `TestSearch_ScopedToCollection` (integration, testcontainers-go + pgvector) asserts a face in another collection is never returned and the plan uses the `collection_id` filter + HNSW index.
- `TestSearch_ExcludesStranger` (integration) asserts a stranger selfie returns zero above threshold.

`internal/quota` + `internal/ratelimit` (property, `rapid`):
- `TestLedger_NeverAdmitsMoreThanCap` for any concurrent arrival pattern.
- `TestRateLimiter_WindowNeverExceeded` for any arrival pattern.
- `TestQuota_ReserveCommitExpire` (integration) asserts reconcile trues-up and unused reservations expire.

`internal/ingest` (integration):
- `TestIngest_IdempotentReprocess` asserts reprocessing the same key does not duplicate faces.
- `TestIngest_ThumbnailThenFacesThenVisible` asserts call order and that status ends `visible`.
- `TestIngest_RejectsUndecodable` asserts magic-byte failure -> `rejected`, no retry, strike bump.
- `TestIngest_CascadeDelete` asserts removing a photo wipes faces + embeddings + match rows.

`internal/storage` (unit, httptest fake R2):
- `TestPresignPut_BindsSingleKeyAndRange` asserts the signed POST is scoped to one key with a `content-length-range`.
- `TestPresignGet_HasExpiryAndNoCreds` asserts TTL baked in, no credential leaks to the URL.
- `TestR2Errors_MapToSentinels` table-driven over the 19.5 mapping.

`internal/embed` (unit, httptest fake sidecar):
- `TestEmbed_EmptyFacesIsNotError`.
- `TestEmbed_Retries5xxTerminatesOn4xx`.
- `TestEmbed_ReturnsNormalisedVectors` asserts 512-d, L2-normalised.

Formal (FizzBee, section 14): ingest liveness (every accepted upload eventually `visible` or dead-lettered), ACL safety (no non-matched key ever served), retention safety (deleted biometric data never resurfaces). Proven invariants become the `rapid` oracles above.

E2E (Playwright): join -> consent -> selfie -> only-my-photos; pasted non-matched object URL fails; thumbs before full-res.

### 19.10 Open questions (LLD-level, with proposed defaults)

1. **Auth owner v1: our argon2id sessions or Supabase GoTrue?** The flows are written behind `SessionStore` so either fits. *Default: Supabase GoTrue for v1 (section 12b buys the anon-to-permanent conversion for free), our argon2id impl only if we go on-pod.*
2. **Reconcile trigger: R2 event notification + Cloudflare Queue, or the client done-ping?** *Default: client done-ping for Stage 0 (one box, no Queue dependency), switch to R2 events at Stage 1 (section 10). Both land in F2, so the switch is one adapter.*
3. **Borderline confirmation storage: a separate `pending_matches` table or `confirmed=false` rows in `viewer_matches`?** *Default: `confirmed=false` rows; `ListMyPhotos` filters `confirmed=true`, the confirm endpoint flips the flag. One table, no migration churn.*
4. **Thumbnail cgo: govips (libvips, fast, cgo) or pure-Go `imaging`?** *Default: govips given 625k-12.5M image backlog (section 10); pure-Go fallback only if the build box cannot carry libvips.*
5. **k and threshold constants in F4:** k=500, strict/borderline cutoffs. *Default: placeholders until P0 (section 7) measures the precision/recall curve on real photos; P0 writes the two constants into config, not code.*

## 17. Next step

Once you answer the remaining section 8 decisions (false-positive tolerance, how the 100 GB arrives, and scale: the retention posture is now proposed above), I will turn this into a tracked clawtask project and dispatch P0 (the accuracy spike) to dev as the first concrete step.
