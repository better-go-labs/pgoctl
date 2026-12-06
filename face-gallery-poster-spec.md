# Face Gallery — Printable QR Poster Spec
**Date:** 2026-12-04
**Owner:** PM
**Status:** Ready for design/dev lane

---

## What This Is

A printable A4/letter poster hosts can generate from the event gallery dashboard. It goes up at the event venue (entrance table, bar, photo booth backdrop) and drives guest photo discovery: scan the QR → see photos of yourself.

---

## Variants

### Current (baseline)
- QR code on white background
- Event name text
- "Scan to find your photos" line

### New: Event Cover Image Variant (this spec)

Add a host-chosen cover image that fills the upper portion of the poster. The QR + text sit below or overlaid in a white/frosted band.

---

## Layout (portrait, A4/letter)

```
┌─────────────────────────────┐
│                             │
│   [HOST-CHOSEN COVER IMAGE] │  ~55% of height
│   (venue shot, branded      │
│    banner, or couple photo) │
│                             │
├─────────────────────────────┤
│  [Event Name]               │  
│  [Date / optional tagline]  │  ~45% of height
│                             │
│       ┌───────┐             │
│       │  QR   │             │
│       └───────┘             │
│                             │
│  Scan to find your photos   │
│  [powered-by / logo strip]  │
└─────────────────────────────┘
```

---

## Cover Image: Source & Privacy Constraint

**Source:** Host upload or host selection at event setup time only.
- Uploaded during event creation or from the event dashboard before printing.
- Options: venue/location shot, event's branded banner, couple/host photo, custom image.

**Hard constraint — do not auto-pull:**
- Never auto-select a guest's face or any photo from the guest upload stream as the cover.
- Reason: the printed poster is a physical, public artifact. Surfacing a guest's face without their explicit consent on something that gets printed and hung in a public space is a privacy violation.
- This constraint applies even if a guest photo would be "visually stronger." Host intent and explicit selection are required.

**Fallback if no cover image uploaded:**
- Default to a branded gradient/pattern (Celebration palette) so the poster still looks intentional.
- Do not silently fall back to a guest photo under any condition.

---

## Content Elements (required)

| Element | Required | Notes |
|---------|----------|-------|
| Cover image | Optional (has fallback) | Host-chosen only |
| Event name | Yes | From event metadata |
| QR code | Yes | Deep-links to gallery with auto-face-match |
| CTA line | Yes | "Scan to find your photos" |
| Date / venue | Optional | Host toggles in dashboard |
| Logo/powered-by strip | Yes | Small, bottom of text band |

---

## Print Spec

- Output: PDF (A4 + US Letter, host selects)
- Resolution: 300 DPI equivalent
- Bleed: 3mm all sides
- Safe zone: 10mm from edge for all text/QR
- QR minimum size: 35mm × 35mm (scannable from ~1m)
- Cover image: crop to fill, host can reposition (drag focal point)

---

## Done When

- [ ] Figma frame (or equivalent design mockup) shows both poster states: cover-image variant + fallback gradient
- [ ] Privacy constraint (host-chosen only, no auto-pull) is annotated in the design notes visible to dev
- [ ] PDF export spec is documented

---

## Notes for Dev Lane

When implementing the cover image upload flow:
- The image picker must live in host-facing event setup, not in any guest-facing flow.
- The PDF generation endpoint must reject any image source that is not a host-uploaded asset (block gallery photo IDs from being passed as cover).
- Log/audit the cover image source so it's auditable: `cover_image_source: "host_upload" | "host_selection" | "default_fallback"`.
