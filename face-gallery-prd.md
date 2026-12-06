# Face-Match Photo Gallery, PRD

Owner: Gyanesh. Drafted by main (foreman). Status: DRAFT, 2026-12-02.

Product Requirements Document, the *what* and *why*. Follows the Design OS (buildermethods/design-os) Product Planning stage: vision, roadmap, data shape. The companion [HLD / architecture doc](face-gallery-plan.md) is the *how*; its section 18 holds the Design System stage.

## 1. Vision

**Everyone who was there, one selfie away.** Upload or crowd-source a photo library from any event, and every attendee instantly gets just their own photos by taking a single selfie, privately, with no manual tagging and no scrolling through thousands of strangers' pictures.

## 2. Problem & opportunity

- **Problem.** After weddings, parties, conferences and shoots, photos sit in giant shared drives nobody sorts. Guests never find the shots they are in; photographers manually cull and deliver; organizers field "can you send me the ones with me?" for weeks. Hand tagging does not scale past a few hundred photos.
- **Opportunity.** Face-matching turns a 20-50 GB dump into a self-service "find yourself" gallery. Hosts save hours and look professional; guests get their photos in seconds; every guest is a viral touchpoint who may host next. Proven shape (Waldo Photos, PhotoDay) but under-served for casual hosts and crowd-sourced party mode.

## 3. Target users

ICP is a hypothesis, not a decision (see section 13). These are candidate segments ordered by current bet: the casual host is the lead, but the organizer and photographer segments are live alternatives, not ruled out.

- **Host, casual (lead bet).** Wedding / party / reunion host, not selling photos. Wants one QR link, guests self-serve their photos, and the set kept safe for years. Pays a flat host price.
- **Host, organizer / party.** Conference, club, or party host. Wants a share link/QR and crowd-sourced uploads from attendees. Pays per-event or Starter.
- **Host, photographer (alternative ICP).** Wedding/event pro or semi-pro. Uploads 25-50 GB per event; wants fast delivery, branding, downloads. Pays monthly or per-event.
- **Guest, attendee.** Opens a link on their phone, uploads a selfie, gets their photos. Free. May claim an account and become a host (the top of the loop).

## 4. Jobs to be done

Host: deliver everyone's photos without culling by hand; let attendees self-serve; let guests contribute into one pool (party mode); keep photos safe and available for years. Guest: show only the photos I am in; find them in seconds on my phone with no app install; keep my face data private and deletable; let me save my photos and return later.

## 5. Goals & non-goals

- **Goals (v1):** self-serve face-matched galleries from a large upload; share link + per-face privacy, anonymous-first/claim-later; party mode with crowd uploads + moderation; generous cheap long-term storage with topups; conservative accuracy (never show a stranger's photo).
- **Non-goals (v1):** photo editing/retouching; print-sale commerce/marketplace; video face-matching; native mobile apps; public/SEO galleries (strictly private-by-match).

## 6. Functional requirements

- **Ingest:** resumable direct-to-R2 upload (25-50 GB), per-object size cap, throttled processing with a live progress bar.
- **Face pipeline:** detect + embed every face; collection-scoped nearest-neighbour match; dedupe to an image set.
- **Sharing:** per-collection share link + result link (capability URLs); event join code + QR for party mode.
- **Auth / claim:** anonymous selfie session, then optional email/password claim; same face aggregates across collections.
- **Gallery:** thumbnail-first grid (batched signed URLs), full-res lightbox on click, byte-level ACL.
- **Host tools:** create/manage collections & events, moderation (remove photo/participant, approve-first), billing.

## 7. Non-functional requirements

- **Privacy (biometric):** consent at enrol, raw selfie discarded after embedding, delete-my-data, retention policy; GDPR/BIPA-aware.
- **Accuracy:** bias conservative, a missed photo over a stranger's photo; one-tap confirm on borderline.
- **Performance:** time-to-first-photo in seconds after selfie; thumbnails first; progress visible during ingest.
- **Scale (v1):** 100 hosts / ~2.5 TB; architected so 1000 hosts / 50 TB is added hardware, not a rewrite.
- **Security:** capability URLs, short TTLs, server-authored keys, velocity/quota limits, no bucket or credentials to the client.
- **Accessibility:** responsive mobile-first, no app install, keyboard + screen-reader support, reduced-motion honoured.

## 8. Success metrics

- **Guest activation:** percent of guests who open a link and successfully get their matched photos (north-star of the viral loop).
- **Host conversion:** 30-50% of active hosts on a paid plan (drives MRR, HLD section 5b).
- **Match quality:** near-zero false positives (precision >= recall); P0 spike sets the threshold on real data.
- **Loop / k-factor:** guest -> host conversion, share rate, invites per event. The engine behind section 14; instrument from P3.
- Supporting: time-to-first-photo, ingest completion rate, retention/renewal.

## 9. Scope

- **In, v1 (P0-P3):** accuracy spike; storage + resumable ingest + thumbnails; face pipeline; auth + selfie match + gallery; share link + claim; party mode basics; billing + generous retention.
- **Later, P4+:** incremental auto-match of new uploads; print/download commerce; advanced moderation; HIGH-tier scale-out; white-label/API depth; possibly video.

### Future scope: optional paid prints (BET-10)

Once the core free flow is live, offer physical prints as a separately chargeable add-on. Fulfilled via a print-on-demand vendor (Prodigi, Printful, or Gelato) that handles print + ship end to end, so we pipe the selected image to an order and track status by webhook. This sits entirely outside the core free flow, the right shape for a phase-2 monetization lever. Two SKUs:

- **Per-guest print:** the specific photo memory a guest selected.
- **Host album:** a bound album covering the whole collection.

Pre-work before it is buildable:

1. **Shipping address capture** at signup/checkout: new PII, so explicit consent + storage handling on top of the biometric posture (section 7).
2. **Print-vendor integration + fulfillment tracking:** order creation API plus webhook status (submitted, printed, shipped, delivered) surfaced back to the buyer.
3. **Margin math per SKU** so the separate charge clears print cost + shipping with margin, per vendor and per region.
4. **Payment hook for the add-on:** reuse the existing billing rail as a one-off line item, not a subscription.

## 10. Data shape (product view)

High-level entities (full schema in HLD section 4): a **Collection** (an event/library, private or event-mode, with a share token) holds **Images** (each with faces). A **Viewer** uploads a selfie (reference embedding), producing **Matches** (viewer <-> images) that form the per-person ACL. A Viewer can claim a **User** account; Hosts are Users who own Collections.

## 11. Roadmap

P0 validate accuracy -> P1 ingest + storage -> P2 face pipeline -> P3 match + gallery + share -> P4+ party, billing, scale.

## 12. Risks & open questions

- **Impersonation** (uploading someone else's face to harvest their photos): mitigate with camera capture + liveness; inherent, accept + moderate.
- **Biometric regulation** (GDPR/BIPA): consent + retention + delete are launch-blocking; posture in HLD section 06.
- **Open:** a real photo sample for the P0 accuracy spike; market/pricing validation against comparables (addressed in section 13).
- **Open (ICP):** which ICP we build for is unresolved (casual host vs photographer/semi-pro vs event organizer vs community/club). Candidate ICPs and their competitive value are mapped in 13.6-13.8; the choice needs demand validation, not just positioning logic.

## 13. Competitive landscape

Researched Dec 2026 from public sources (vendor pricing pages, app stores, review sites). Prices and tiers shift often, so figures below are indicative and must be re-confirmed on each vendor's live pricing page before any pricing decision. This section answers the "validate against comparables" open question in section 12.

**Executive takeaway.** Face-match event galleries are a proven shape with three distinct camps: (1) **pro delivery platforms** built for photographers who sell prints (PhotoDay, Pic-Time, Pixieset); (2) **event face-delivery services** that push each guest their photos (Waldo, FotoOwl); and (3) **casual guest-photo apps** for weddings and parties, most of which collect photos but do not do real face matching (Joy, POV, Wedding Mellows), with a few selfie-match newcomers (Evoto Instant, Fotny). Nobody owns the gap we are aiming at: a casual, privacy-first, crowd-sourced "party mode" with anonymous-first selfie match and generous cheap long-term storage, priced for the non-professional host. The biggest threat is not a paid rival but free defaults (Google Photos face grouping) and the low switching cost of "just make a shared album."

**ICP is still a hypothesis, not a decision.** The casual host is our leading bet, but it is unproven, and the photographer / semi-pro and event-organizer segments are legitimate markets the incumbents already monetize well. We treat the ICP as a set of competing hypotheses to validate (see 13.6), and the positioning maps below (13.8) are built so we can see which segment actually has defensible whitespace rather than assuming the answer.

### Competitor profiles

- **Waldo Photos.** Consumer and event face-delivery; sorts a photographer's event shots and pushes each person their matches by SMS/app alert, QR/SMS join, photo moderation. Positioned for camps, sports, schools, and event pros. Event plan around $49.99 per event with roughly 50 GB storage (their event page); also runs consumer subscription tiers. Strong brand, 12,000+ reviews. Pro/photographer-centric, not crowd-sourced guest uploads.
- **PhotoDay (FaceFind).** Volume photographer sales platform (schools, sports, dance, events) with FaceFind facial clustering plus a Capture app. No monthly subscription; monetizes a transaction fee on print/photo sales (as low as ~6% for the highest-volume studios). Commerce-first: the entire model assumes the host is selling photos, which our casual/party host is not.
- **Pic-Time / Pixieset.** Photographer client-gallery platforms. Both added AI search; Pic-Time gates photographer selfie/people search to its Professional tier (~$21/mo annual) and client-facing face search ("Smart Search") to Advanced; Pixieset Pro is ~$24/mo. Polished galleries and delivery, but face match is a feature bolted onto a pro workflow, gated behind higher tiers, and not aimed at anonymous guests or party crowd-sourcing.
- **FotoOwl.** The closest direct selfie-search competitor. Event face-search platform: upload photos, guests find themselves by selfie (no app), delivery via browser/WhatsApp/Beam, plus photo selling. Free "Rider" tier (1,000 images, AI face search) then paid subscription tiers by guest count/storage; claims 99.8% face accuracy (vendor figure, unverified). Built for event volume and photographer selling more than casual one-off hosts; some features must be enabled at event creation.
- **Casual guest-photo apps (indirect).** Joy "Moments," POV (pov.camera), Wedding Mellows, Share-O-Matic: QR-based crowd-collection for weddings/parties, mostly a shared timeline with little or no real face match. A few newcomers do selfie match: Evoto Instant (FaceKey Gallery, selfie + email), Fotny ("one selfie" guest find). These own the casual crowd-sourced use case but mostly lack conservative, privacy-first face matching.
- **Google Photos (indirect, free).** Face grouping is private-by-default and free; the ambient "just share a Google album" habit is the real default-competitor. It does not do cross-attendee selfie match on a shared event pool, and face grouping is region-limited and biometric-flagged, but it sets the "why pay" bar.

### Feature comparison matrix

| Capability | Us (v1) | Waldo | PhotoDay | Pic-Time / Pixieset | FotoOwl | Casual apps (Joy/POV) |
|---|---|---|---|---|---|---|
| Guest selfie -> own photos | Yes | Yes | Yes | Yes (higher tier) | Yes | Mostly no |
| No app install (web) | Yes | Partial (app/SMS) | Yes | Yes | Yes | Mixed |
| Anonymous-first, claim later | Yes | No | No | No | No | No |
| Crowd-sourced guest uploads (party mode) | Yes | No | No | No | Partial | Yes |
| Built for casual (non-pro) hosts | Yes | Partial | No | No | Partial | Yes |
| Conservative accuracy (precision over recall) | Yes | Unclear | Unclear | Unclear | Vendor claim 99.8% | n/a |
| Privacy posture (raw selfie discarded, delete-my-data) | Yes | Unclear | Unclear | Unclear | Consent noted | Weak |
| Generous cheap long-term storage + topups | Yes | ~50 GB/event | Tied to sales | Tier storage | Tier storage | Phone-roll |
| Print/commerce selling | Later (P4+) | Yes | Core | Yes | Yes | No |

Key takeaway: we lead on anonymous-first claim-later, crowd-sourced party mode, privacy posture, and casual-host fit; we deliberately lag on print/commerce selling (a non-goal for v1) and on polished pro delivery features.

### Pricing comparison (indicative, confirm live)

| Player | Model | Indicative price |
|---|---|---|
| Us (v1) | Host plan + per-event, generous storage, guest free | See HLD section 16 |
| Waldo | Per-event / consumer sub | ~$49.99 per event (incl. ~50 GB) |
| PhotoDay | Transaction fee on sales, no sub | ~6%+ of sales (volume-dependent) |
| Pic-Time | Monthly, face search on higher tier | ~$21/mo (annual), Advanced for client face search |
| Pixieset | Monthly | ~$24/mo (Pro, annual) |
| FotoOwl | Freemium + subscription | Free Rider (1,000 images); paid by guests/storage |
| Casual apps | Freemium / per-event | Free to low per-event |

Price positioning: the pro platforms monetize the photographer (subscription or sales cut); we monetize the host directly while keeping guests free, which fits casual/party hosts who are not selling photos. Our wedge is a flat, predictable host price with generous storage versus per-event storage caps or sales-tied economics.

### Opportunities and threats

**Opportunities (where we can win)**
1. **Casual crowd-sourced party mode.** Pro tools assume one photographer uploading; casual apps collect but do not face-match. A privacy-first, selfie-match, guest-contributed pool is genuinely under-served.
2. **Anonymous-first, claim-later.** No major competitor lets a guest get their photos with zero signup and optionally claim later. This is the viral-loop and friction advantage.
3. **Privacy as positioning.** Biometric-forward transparency (consent at enrol, raw selfie discarded after embedding, delete-my-data, retention policy) is a differentiator at a moment when guests are wary and regulation (GDPR/BIPA) is tightening.
4. **Generous cheap long-term storage.** Competitors cap per-event storage or tie it to sales; "keep everyone's photos safe for years" is a clear host promise.

**Threats (what to watch)**
1. **Free defaults.** Google Photos face grouping and "just share an album" set a hard "why pay" bar; the product must feel obviously better for the shared-event case.
2. **Incumbents adding party mode.** Waldo/FotoOwl could extend from pro delivery into casual crowd-sourcing; our moat has to be UX + privacy + price, not just the feature.
3. **Accuracy/trust failure.** A single false positive (a stranger's photos shown) is reputationally fatal in this category; our conservative-accuracy stance is a requirement, not a nicety.
4. **Biometric regulation.** The same regulation that is our positioning edge is also a launch-blocking compliance cost (section 12, HLD section 06).

### Strategic implications for v1
1. **Lead the positioning on the two things nobody else does well:** anonymous-first claim-later and privacy-first crowd-sourced party mode. Do not position as "a cheaper Pic-Time."
2. **Keep print/commerce a deliberate non-goal for v1** (section 5); it is the incumbents' core and a distraction from our wedge.
3. **Price the host directly, keep guests free** (contrast with photographer-subscription and sales-cut models), with generous storage as the headline host benefit.
4. **Treat conservative accuracy and the biometric privacy posture as table-stakes differentiators**, validated in the P0 spike before any launch claim.

### 13.6 Candidate ICPs (still a hypothesis)

We have not proven who the ideal customer is. Five candidate ICPs are plausible; each already has an incumbent who serves it, so "where can we deliver more value than the incumbent" is the real question, not "is the segment real."

| Candidate ICP | Who they are | What they want | Incumbent that owns it today | Our angle (hypothesis) |
|---|---|---|---|---|
| Casual host (lead bet) | Wedding/party/reunion host, not selling photos | One link, guests self-serve their photos, photos safe for years | Google Photos / casual apps (weak face match) | Anonymous-first selfie match + privacy + flat host price |
| Semi-pro / solo photographer | Side-hustle or boutique event shooter | Fast delivery, light branding, maybe sell a few prints | Pic-Time / Pixieset / Waldo | Cheaper, faster face delivery without a full pro suite |
| Volume photographer | School / sports / dance studios | Clustering at scale + print sales engine | PhotoDay (FaceFind) | Weak fit; commerce is their core, our non-goal |
| Event organizer / venue | Conference, festival, club, brand event | Push each attendee their photos, QR join, moderation | Waldo / FotoOwl | Crowd-sourced party mode + no-app guest flow |
| Community / club / team | Sports club, school parent group, alumni | Shared pool everyone contributes to, find-yourself | Casual apps / shared albums | Face match over a messy multi-uploader pool |

The maps in 13.8 are the tool for choosing among these: they show that the casual-host and community/organizer corners have real whitespace, while the photographer corners are crowded by well-funded incumbents whose core model (print commerce) is our deliberate non-goal.

### 13.7 Customer value: how much we deliver vs the incumbent, per ICP

"Value" here = how well the jobs-to-be-done (section 4) are served for that buyer, net of cost and friction. Ratings are directional (High / Med / Low), judged from the 13.x research, not benchmarked.

| Candidate ICP | Best incumbent today | Incumbent value | Our value (v1 hypothesis) | Where we add value | Verdict |
|---|---|---|---|---|---|
| Casual host | Google Photos / casual apps | Med (free, but no real cross-guest face match) | High | Real selfie match + anonymous-first + privacy + storage | Strongest whitespace |
| Community / club / team | Casual apps / shared albums | Low-Med (collects, barely matches) | High | Face match over a crowd-sourced multi-uploader pool | Strong, adjacent to lead |
| Event organizer / venue | Waldo / FotoOwl | High (built for this, polished) | Med-High | No-app guest flow + privacy + flat price, but less proven at scale | Contested, winnable on UX+price |
| Semi-pro photographer | Pic-Time / Pixieset / Waldo | High (mature delivery + galleries) | Med | Cheaper and simpler, but we lack galleries/branding/commerce | Hard; incumbents strong |
| Volume photographer | PhotoDay | High (commerce engine is the point) | Low | Little: their value IS print sales, which we don't do | Avoid for v1 |

Read: our relative value advantage is largest exactly where the incumbent's value is weakest (casual + community), and shrinks as we move toward the professional/commerce end where incumbents are strong and their core overlaps our non-goals.

### 13.8 Competitive positioning maps (2D)

Directional positions from the 13.x research, not scored from benchmarks. "Pro galleries" = Pic-Time / Pixieset. "Casual apps" = Joy / POV / shared-album style. Find "Us (v1)" in each map; the prose under each says the takeaway.

**Map 1 - Cost to customer vs feature breadth** (the cost/feature matrix). Bottom-right = most value for money.

```mermaid
quadrantChart
    title Cost to customer vs feature breadth
    x-axis Narrow feature set --> Broad feature suite
    y-axis Low cost --> High cost
    quadrant-1 Premium full suite
    quadrant-2 Costly for what it does
    quadrant-3 Cheap and basic
    quadrant-4 Focused value for money
    "Us (v1)": [0.52, 0.28]
    "Waldo": [0.62, 0.62]
    "PhotoDay": [0.78, 0.6]
    "Pro galleries": [0.82, 0.78]
    "FotoOwl": [0.66, 0.4]
    "Casual apps": [0.26, 0.24]
    "Google Photos": [0.3, 0.06]
```

Takeaway: the pro tools sit top-right (broad but expensive for a casual buyer); free defaults sit bottom-left (cheap but thin). Our target is bottom-right: a focused face-match feature set at a low, predictable host price. That corner is open.

**Map 2 - Who it is built for (pro vs casual) vs face-match capability.** Top-right = strong face match for casual hosts; this is the wedge.

```mermaid
quadrantChart
    title Built-for vs face-match capability
    x-axis Built for pros --> Built for casual hosts
    y-axis Weak face match --> Strong face match
    quadrant-1 Strong match, casual (our wedge)
    quadrant-2 Strong match, pro tools
    quadrant-3 Weak match, pro workflow
    quadrant-4 Weak match, casual apps
    "Us (v1)": [0.8, 0.82]
    "Waldo": [0.35, 0.8]
    "PhotoDay": [0.2, 0.75]
    "Pro galleries": [0.26, 0.55]
    "FotoOwl": [0.5, 0.85]
    "Casual apps": [0.85, 0.2]
    "Google Photos": [0.7, 0.45]
```

Takeaway: strong face match today clusters on the pro/left side; the casual/right side is strong only on weak-match apps and partial-match Google Photos. The top-right (strong match built for casual) is empty except us. This is the single clearest whitespace.

**Map 3 - Guest friction vs privacy posture.** Top-right = frictionless for guests and privacy-first.

```mermaid
quadrantChart
    title Guest friction vs privacy posture
    x-axis High guest friction --> Frictionless for guests
    y-axis Weak privacy posture --> Privacy-first
    quadrant-1 Frictionless and private (our wedge)
    quadrant-2 Private but higher friction
    quadrant-3 Friction and weak privacy
    quadrant-4 Easy but weak on privacy
    "Us (v1)": [0.85, 0.85]
    "Waldo": [0.4, 0.45]
    "PhotoDay": [0.3, 0.42]
    "Pro galleries": [0.45, 0.45]
    "FotoOwl": [0.72, 0.55]
    "Casual apps": [0.62, 0.3]
    "Google Photos": [0.35, 0.82]
```

Takeaway: Google Photos is private but account-gated (friction); casual apps are easy but weak on privacy. Nobody combines anonymous-first, no-signup guest access with a hard privacy posture. That is our second defensible corner and the viral-loop advantage.

**Map 4 - ICP / monetization map: who you monetize vs product orientation.** This is the map for the ICP question.

```mermaid
quadrantChart
    title Who you monetize vs product orientation
    x-axis Monetize the photographer --> Monetize the host
    y-axis Commerce / print-selling --> Experience / privacy
    quadrant-1 Host-paid experience (our bet)
    quadrant-2 Photographer-paid experience
    quadrant-3 Photographer-paid commerce
    quadrant-4 Host-paid commerce
    "Us (v1)": [0.85, 0.85]
    "Waldo": [0.6, 0.6]
    "PhotoDay": [0.15, 0.15]
    "Pro galleries": [0.22, 0.3]
    "FotoOwl": [0.42, 0.45]
    "Casual apps": [0.8, 0.75]
    "Google Photos": [0.75, 0.9]
```

Takeaway: the host-paid / experience-first corner (top-right) is shared with casual apps and Google Photos, so the quadrant alone is not a moat: our differentiation there is face match + privacy, not the business model. The photographer-paid / commerce corner (bottom-left) is where the money and the strong incumbents are. Choosing the casual host ICP means deliberately walking away from the better-monetized corner, which is the central strategic bet to validate.

**Map 5 - Indicative annual cost to a casual host** (4 events/year, ~1,500 photos each, host is not selling photos). Apples-to-apples lens on the cost/feature point; PhotoDay omitted because its model is a sales cut (near $0 if not selling, but it requires selling). Figures indicative, confirm live.

```mermaid
xychart-beta
    title "Indicative annual cost to a casual host (4 events/yr, not selling)"
    x-axis ["Google Photos", "Casual apps", "FotoOwl", "Waldo", "Pic-Time", "Pixieset"]
    y-axis "USD per year" 0 --> 300
    bar [0, 30, 60, 200, 252, 288]
```

Takeaway: for a casual host who is not selling photos, the pro subscription tools cost $200-290/year, FotoOwl and casual apps are near-free to cheap, and Google Photos is effectively free. Our opportunity is a flat host price far below the pro tools while delivering the face match the cheap options lack. Our own number is TBD (HLD section 16); the target band is clearly "well under the pro tools, above pure-free, justified by face match + storage + privacy."

**One line across all maps:** our defensible whitespace is casual/community hosts who want real face match, frictionless anonymous guest access, and a hard privacy posture, at a low flat price. The closer any ICP sits to the professional/commerce end, the more we are fighting strong incumbents on their home turf, and the more our v1 non-goals (print/commerce) hurt us.
