# Phase 5 (Day 5) — Deploy to Render, wss verification, README, demo

Read first: PROJECT.md "Render free tier facts", SPEC.md §9.

## Goal
A public `wss://…onrender.com/ws` the app connects to from anywhere, a README an interviewer can follow in 3 minutes, and a demo clip.

## Checklist
### Docker and build
- [ ] Multi-stage `Dockerfile` using a **Go 1.27.x** builder image (check the tag exists, e.g. `golang:1.27`, and that its patch level is ≥ 1.27.5; if Render/Docker Hub lag, pin the newest available and note it). Static binary (`CGO_ENABLED=0`), distroless or alpine runtime, non-root user, fence fixture embedded.
- [ ] Binds `0.0.0.0:$PORT` (Render's default is 10000). `/healthz` is the health check path.
- [ ] `docker build` and run locally if Docker is available; otherwise say it wasn't tested.

### Render
- [ ] Free web service from the repo (Docker). Env vars: `SIM_TOKEN` (random, only in Render's dashboard), `MAX_CLIENTS`, `ORIGIN_PATTERNS` as needed. No secrets in the repo.
- [ ] Verify `wss://` works from a laptop client and the phone on cellular.
- [ ] **Measure the idle behaviour** (don't assume): (a) leave the app connected with the 5 s `ping` for 20+ min, confirm no spin-down; (b) close the app, wait > 15 min, confirm the cold start (~1 min) and that the app shows `connecting`/`reconnecting` rather than an error; (c) test whether a protocol-level ping frame alone keeps it awake (write down the result either way).
- [ ] Cold start vs the 10 s hello timeout: during the ~1 min wake-up the app should keep retrying with backoff and show "server waking up / reconnecting", never an error screen. Record what you see.
- [ ] Confirm restart behaviour: redeploy while connected → app reconnects, sees new `instance_id`, shows "server restarted".
- [ ] Check logs for the first-request-after-spin-up path (no panics, no leaks).

### App
- [ ] Settings default URL points at the Render service; release/prod config doesn't contain a laptop IP.
- [ ] Expo date check again: SDK 58 vs 59 state of store Expo Go; document exactly how to run the app (Expo Go or dev build).

### README (the real deliverable)
- [ ] Problem, 60-second demo GIF/video, architecture diagram, how to run both halves, the six design decisions (PROJECT.md), the state machine diagram, test counts and mutation results, load-test numbers, limits.
- [ ] **Disclaimer** (PROJECT.md) at the top, plus "simulation only, fictional fence, not validated against real flights".
- [ ] "What I'd do next": SITL via MAVLink, predicted breach, multi-drone.

### Demo
- [ ] Record: normal patrol → east_breach (red + haptic) → airplane mode (offline, not "inside") → restore (alert replayed).

## What "done" looks like
Anyone with the README can hit the live URL, run a scenario with curl (given the token, or watch the default loop), and see the app react. Notes record what you measured about Render, with dates.

## Explicitly NOT today
Phase 6 (MAVLink/SITL), custom domains, paid tiers, analytics.

## Traps
- Putting `SIM_TOKEN` in the repo or the app bundle.
- Believing the 15-min rule from memory instead of testing it (Render changed it in Feb 2026).
- Demoing against the laptop and shipping an app that points at it.
- A README that omits the disclaimer or oversells ("safety system", "real-time guarantees").