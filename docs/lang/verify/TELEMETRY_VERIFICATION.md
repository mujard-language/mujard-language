# Telemetry physical verification (P2)

Procedure and evidence template for proving the runtime telemetry module on real
hardware. Firmware sources are the `telemetry-verify*.muj` files in this folder;
build them with `mujard build <file>.muj --offline --board <board>` (the `board`
line inside each file must match).

**Important:** `mujard.exe` embeds the runtime at *its* build time. After changing
`tools/mujard/lang/runtime/mujard_rt.cpp`, rebuild the CLI
(`go build -o mujard.exe .` in `tools/mujard`) before building firmware, or the
firmware silently contains the old runtime. Verify a built image actually contains
telemetry: `strings firmware.bin | grep telemetry` (for `.hex`, decode with
`avr-objcopy -I ihex -O binary` first).

## Boards and files

| Board | Source | Build command | Artifact |
|---|---|---|---|
| Arduino Uno | `telemetry-verify.muj` | `--board uno` | `.hex` |
| Arduino Nano | `telemetry-verify-nano.muj` | `--board nano` | `.hex` |
| ESP32 DevKit | `telemetry-verify-esp32.muj` | `--board esp32` | `.bin` |
| Raspberry Pi Pico | `telemetry-verify-pico.muj` | `--board pico` | `.uf2` |
| Uno (watchdog) | `telemetry-verify-wdog.muj` | `--board uno` | `.hex` |

The sketch drives `led` (blink ~5 Hz - proves the program keeps running), holds
`drive` HIGH (pad-readback test: briefly short it to GND), `btn` as input pullup,
`sense` as plain input. ESP32 uses GPIO25/26/27/33 (GPIO7 is flash, GPIO2 strapping);
Pico uses the same numbers as the AVR sketch (all valid GPIOs).

## Enabling telemetry

Nothing is emitted until the host sends (serial monitor, or the app's mirror link):

```
\x1FM1 telemetry\ton\tpins,adc,event\t250
```

Expect a `telemetry` status reply (`on`, groups, interval) followed by `pins`,
`adc` and one `event` snapshot per interval. `telemetry-verify.ps1` automates the
serial capture on Windows (set `$Port`/`$Baud`, run, watch the log).

## Checks and expected evidence

| # | Check | Procedure | Expected |
|---|---|---|---|
| 1 | Disabled by default | Boot, say nothing for 10 s | Only `hello` + `telemetry off`; zero telemetry lines |
| 2 | Status ack | Send the command above | `telemetry` status: `on`, `pins,adc,event`, interval |
| 3 | GPIO direction | `pins` snapshot | `led`/`drive` show `o`, `btn` shows `p`, `sense` shows `i` |
| 4 | Pad readback | Short `drive` to GND for ~1 s | Its `level` goes `1`→`0` while the latch stays HIGH; releases back |
| 5 | ADC raw | `adc` group on | Uno/Nano: channels 0-5 raw counts; touch A0 → counts move |
| 6 | ADC volts | Uno/Nano only | `volts` present on default AVcc reference; absent after `analogReference(EXTERNAL)` or on ESP32/Pico (never emitted there) |
| 7 | ESP32 ADC | ESP32 only | `adc` ids are GPIO32-39, raw counts only, no `volts` field |
| 8 | Event | First snapshot after boot | `event` with `boot` (+ `mcusr=0xNN` on AVR, `reason=N` on ESP32, `reason=0xNN` on Pico) |
| 9 | Rate floor | `on ... 50`, count messages over 10 s | Per-group spacing >= ~50 ms; <= 1 telemetry line per scheduler pass; program `print` lines unaffected |
| 10 | Program safety | Watch `ticks=` prints during telemetry | `ticks` keeps incrementing at the programmed rate; LED keeps blinking |
| 11 | Malformed command | Send `telemetry\ton\tbogus\t250`, `off` with groups, interval 10 | Silence - no status reply, telemetry state unchanged |
| 12 | Reboot | Press RESET | New `hello`, `telemetry off` status, fresh `event boot`; old observations must not be applied by the host |
| 13 | Watchdog (AVR) | Flash `telemetry-verify-wdog.muj`, let it reset | `event watchdog` (WDRF) in the first snapshot |
| 14 | Stale observations | Unplug USB mid-stream, re-open host | Host marks old observations stale by receipt age; fresh snapshots restore them |

## Known limits (by design)

- ESP32/RP2040 `pins` covers only pins the runtime configured via `pinMode`
  (tracked modes); raw register writes are invisible. `level` is `digitalRead`
  pad readback.
- ESP32 ADC2 is never reported (shares the radio); non-classic ESP32 variants
  (S2/S3/C3) report `pins`+`event` only.
- RP2040 `event` watchdog detection is best-effort (watchdog reason bit).
- `volts` is AVR-only and only for the AVcc reference; everything else is raw.
