# `x/` — Experimental Incubator

`x/` holds strictly experimental incubator packages while their APIs and invariants stabilize. It is not a permanent home or catch-all directory.

Graduated packages have moved out of `x/`:

- `web`, `media`, `mdpp`, `scene3d`, and `textlayout` live under `stdlib/` as `std.*`.
- `font` was folded into `std.textlayout` (`stdlib/textlayout/`).
- `turboquant` was folded into `std.sci` (`stdlib/sci_turboquant.kd`).
- `netplay` moved to `shimu.netplay`.

The compiler continues to recognize the `x.*` namespace so future experimental packages can incubate here before graduating to `std.*`.
