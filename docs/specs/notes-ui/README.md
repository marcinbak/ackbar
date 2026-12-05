# Notes UI Reference — Variant A (Keep Masonry Grid + Modal)

- **Chosen Variant:** **A** — Collapsible top `"Take a note..."` capture bar, responsive masonry card grid (`Pinned` / `Others`), inline checklist toggles, and centered `<dialog>` edit modal. Preserves Google Keep visual scanning muscle memory while honoring Ackbar's 3 themes (`warm-dark`, `paper-light`, `high-contrast-dark`).

## Rejected Alternatives
- **Variant B (Split Master-Detail):** Sacrificed multi-card visual overview for a permanent editor rail.
- **Variant C (Single-Column Focus Stream):** Showed too few notes above the fold on desktop monitors.

## State Preview Links (`index.html`)
- `?state=default` | `?state=empty` | `?state=loading` | `?state=error` | `?state=offline` | `?state=edge`

## Component-to-Codebase Mapping
| UI Element | Spec State | Target Module |
|---|---|---|
| `[📝 Notes]` header tab | `default` | `web/index.html`, `web/js/app.js` |
| Theme-aware note tints (`--note-bg-*`) | `default` | `web/style.css` (`[data-theme]`) |
| Capture bar + Masonry grid + `<dialog>` | `default`, `empty`, `loading`, `edge` | `web/js/notes.js` |
| Error / Offline banners + SSE reload | `error`, `offline` | `web/js/notes.js`, `web/js/sse.js` |
| Mobile `Notes` tab, staggered grid, editor sheet | all 6 states | `mobile/lib/features/notes/`, `mobile/lib/features/main_navigation_shell.dart` |
