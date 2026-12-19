# Changelog

All notable changes to the Mujard language, compiler and toolchain are documented here.
The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/). The
language is pre-1.0; version numbers track the language version reported by
`mujard --version` and `version.json`.

## [Unreleased]

## [0.2.0] - 2026-12-19 (language version 78)

Covers language versions 70 to 78. Programs written for 0.1.0 keep compiling; see
*Changed* for how waking from sleep behaves now.

### Added

- `ota every <time>`: the board checks for a newer build of its own program over Wi-Fi
  (ESP32 family, ESP8266, Pico W). It installs a build only when the SHA-256, the ECDSA
  P-256 signature and the version all check out; otherwise it keeps the program it has.
  This needs the hosted service: a local build without its OTA keys compiles the line to
  nothing. New diagnostics: C334, C335, B416.
- `use mujard.softpower`: a laptop-style power button - hold to switch off, press to wake
  (`watch`, `outputs`, `sleep`, `hold_time`, `sleep_mode`, `on softpower.off`). Boards that
  can't wake on a pin fall back to a timed sleep or a restart and say so. New diagnostics:
  W624, W625, W626.
- `power.deep_sleep(time, wake_on: event)`: an input can wake the board early; `0 s` with
  `wake_on:` sleeps until the pin.
- Board telemetry in the app protocol: opt-in, read-only reports of pins, analog inputs
  and events, with a procedure for checking it on real boards in `docs/lang/verify/`.
- `mujard manifest show | init | check` for the project file `mujard-project.json`.
  `mujard build` with no arguments uses its board, and `mujard pkg install` records
  packages in it.
- A program outline in the compiler library and the WASM build, for editors.

### Changed

- A `wake_on:` pin now wakes the board on its level, not on an edge. A button still held
  down when the sleep starts wakes the board at once.
- Two-core programs are now proven by real builds on every two-core board in the matrix
  (ESP32, ESP32-S3, Pico, Pico W, RP2350-USB-A), so W618 no longer warns there.

### Fixed

- `stop()`, `off()` and writing to the pin now silence a `tone()` that was started without
  a length.
- `power.sleep(wake_on: ...)` can wake an AVR board from power-down.
- Loops on a second core now yield, so they no longer starve the ESP32 watchdog.

## [0.1.0] - 2026-11-19 (language version 69)

First public release: the repository goes public with a curated, single-commit
history (pre-release private history intentionally unpublished).

### Added

- Initial public import of the open-source components:
  - `docs/lang/` — the normative language specification, built-ins reference,
    per-topic reference pages, tutorials and compile-tested examples
  - `tools/mujard/` — the `mujard` command line: compiler front-end (`check`,
    `gen`, `fmt`, `test`, `repl`, `lsp`), language server, WASM build and the
    hosted-service client
  - `tools/mujard/lang/` — lexer, parser, checker and C++ generator, the
    `mujard_rt` runtime, `.mlib` library descriptions and capability evidence
  - `tools/mujard-build/` — the direct build backend for local firmware builds
  - `toolchain/` — board manifests, package descriptors and the pinned download
    index
- `HISTORY.md` — the project timeline from planning (January 2025) through the
  2026 implementation milestones
- `ROADMAP.md` — public milestones and capability evidence model
- `CONTRIBUTING.md` — the three-homes rule, DCO sign-off and build/test guide
- `.github/` — CI (`gofmt`, `go vet`, `go test` on both modules), the release
  workflow (prebuilt `mujard` + `mujard-build` binaries for Windows, Linux and
  macOS with SHA-256 checksums and an SPDX SBOM), issue/PR templates and
  Dependabot updates
