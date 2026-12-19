# Mujard board ↔ app protocol (Phase 9)

Status: **built over USB serial, 2026-10-22** - board runtime (`tools/mujard/lang/runtime/mujard_rt.cpp`, `app_*`),
generator (`tools/mujard/lang/appgen.go`), the web app's protocol parser and dashboard, and
the Android app's link and dashboard screens, all tested against `app-protocol.golden.json`; not yet run on a
real board and phone. The server-side notify path and the internet relay below are still plans. The runtime's code
lives in `mujard_rt.cpp` rather than a separate `mujard_app.h`, because the print filter and the input router have to
sit in the core anyway.

**Over Bluetooth (2026-11-02, language v60):** a program with `use mujard.ble` also sends every app message over the
BLE link (Nordic-UART TX notify, in 20-byte packets the phone joins up to the LF), and the app's lines it receives
over BLE go to the same handler as serial ones. `ble.send` strips 0x1F like `print`, so a relayed line can't pose as a
message. Board side: `app_mirror` / `app_input_line` (`mujard_rt.h`, not on AVR) and `mujard_ble.h`; phone side:
the Android app's BLE packet and link layer, with the same dashboard behind its app link. Compiled for the ESP32
(esp32:esp32:esp32); not yet run on a real board and phone. Web Bluetooth is still the plain line console.

**Held controls (2026-11-02, language v61):** a `control` line's kind field may also be `button`
(`control "Horn", horn, hold`) or `stick-x` / `stick-y` (`control "Drive", x, y, range`: the y axis is the control
right after the x axis, with the same label; the app draws one joystick). Readers that don't know a kind ignore that
control. While a finger is on a held control the app sends its `set` every 200 ms; on release it sends the rest value
(0, or the range end nearest to 0). The board puts a held control back at rest by itself when 500 ms pass without a
`set` for it (`appTick`), and tells the app with `value` - so a car stops when the phone drops away. Tested on the
host (`runtime_test.cpp`: held controls) and in `app-protocol.golden.json`.

**Wi-Fi (contract 2026-11-02):** a board that serves the app protocol over Wi-Fi listens on TCP **port 8266** and
advertises the mDNS service type **`_mujard._tcp`** (its service name is what the app lists; `board:`/`program:` may
ride as TXT records). The byte stream carries the same M1 lines as serial/BLE, LF-ended both ways; the phone sends
`who` right after connecting, and `set`/`answer` come back on the socket. A held control's failsafe must also fire
when the socket closes or goes quiet, like on BLE. Board side: `wifi.serve("name")` + `wifi.client` (language v62,
ESP32/ESP8266/Pico W in `mujard_wifi.h`); phone side: `wifi/WifiLink.kt`, the Terminal screen's Wi-Fi section - NSD
discovery plus a typed address, with a trust prompt before an unknown board can be driven.

This is what the runtime, the web app, the Android app and the desktop
app implement for the Phase 9 built-ins `show`, `plot`, `notify`, `control` and `ask`
(`MUJARD_IMPLEMENTATION_PLAN.md`, Phase 9). Version **M1**.

## Goals

1. **Works on the serial port that is already there.** No second USB interface, no new driver: a Mujard program's
   app messages travel on the same serial line as `print`, so web serial, Android USB, the desktop app, the Mujard
   board's bridge and the simulator all carry them unchanged.
2. **Can't be forged by data.** A program that prints text it received (a GPS sentence, an MQTT message, a web reply)
   must never be able to fake a `notify` or set a `control`. App messages carry a marker byte that the runtime
   removes from everything a program prints.
3. **Plain serial monitors stay usable.** A message is one line; the marker is an invisible control character;
   everything after it is readable text.
4. **The existing plotters keep working.** `plot` lines also read as Arduino Serial Plotter lines once the marker
   is stripped, which is what Android's `Telemetry.parseSample` and the web plotter already parse.

## Framing

```
<US> M1 <kind> <field> <TAB> <field> <TAB> ... <LF>
```

- `<US>` is the byte 0x1F (ASCII "unit separator") at the **start of a line**. Nothing else in Mujard output starts
  with it: the runtime replaces every 0x1F in printed and logged text with `?` (also inside `uart`, `mqtt` and `http`
  text that a program passes to `print`). This is what makes app messages unforgeable from program data.
- `M1` is the protocol version. A reader ignores lines with a version it doesn't know.
- Fields are separated by TAB (0x09). Inside a field, `\` is written `\\`, TAB `\t`, LF `\n`, CR `\r`, and 0x1F
  `\u`; nothing else is escaped. Text is UTF-8.
- One message per line, at most 240 bytes after escaping; the runtime cuts a longer text field and ends it with `…`.
- Lines are ended with LF (a CR before it is ignored), as `print` already does.

Board → app messages are written by the runtime only (never by generated code directly), through the same output
ring buffer as `print`, so they can't stall the scheduler (spec 6.1).

## Board → app

| Kind | Fields | Sent by | App does |
|---|---|---|---|
| `hello` | program name, board display name, protocol version, program hash (8 hex) | at start-up, and again when the app asks (`who`) | resets the dashboard for this program; a changed hash means the controls changed |
| `control` | id, label, kind (`switch` / `slider`), min, max, step, unit, current value | right after `hello`, one per `control` line | draws the control |
| `show` | label, value text, number (or empty), unit, style (`number` / `gauge` / `light`), gauge min, gauge max | each `show` that runs | updates the tile and its time |
| `plot` | `name=value` pairs, one per field | each `plot` that runs | adds a sample to the plotter (same as `name:value` lines) |
| `notify` | message, `urgent` (`0`/`1`), source line | each `notify` that runs (rate-limited, below) | a phone/desktop notification through the notification centre |
| `ask` | id, question, timeout in seconds | `ask` inside a task | shows a yes/no prompt; answers with `answer` |
| `value` | control id, value | when the program itself changes a controlled variable | moves the control |

Notes:
- `show` and `control` labels are the program's text; the app shows them as text, never as markup.
- `show` sends both the display text ("21.5 °C", "on") and, when there is one, the number in display units, so tiles
  and the plotter can use the number.
- `notify` is limited to one per 10 s **per source line** on the board (spec Appendix A, 2), and again by the app and
  the server (per device and per hour), so a loop can't spam a phone.

## App → board

| Kind | Fields | Board does |
|---|---|---|
| `who` | | sends `hello` and the `control` lines again |
| `set` | control id, value | clamps the value to the control's range (spec 11), stores it in the variable at the next pass of the program, answers with `value` |
| `answer` | ask id, `yes` / `no` | wakes the task waiting in `ask`; a late or unknown id is ignored |

App → board messages use the same framing. The runtime's serial reader takes lines that start with 0x1F out of the
input before `on serial.line` / `serial.read_line()` see them, so a program never receives them as text.

Values: a switch's value is `0`/`1`; a slider's is a decimal number in the control's display unit ("40" for 40 % ;
the runtime converts to the base unit). A value that doesn't parse, or a control id that doesn't exist, is ignored.

## Safety rules

- **Clamping is on the board.** Whatever the app sends, a `control` variable stays inside its declared range; a
  switch only takes true/false. The app's own limits are a convenience, not the protection.
- **`set` never runs code.** It only writes the variable; the program reacts on its next pass like with any other
  variable change (`when`, `changed()`).
- **No secrets.** The checker already refuses secrets in `show`, `plot`, `notify` (C323); the protocol has no field
  that could carry one.
- **A halted program** (runtime error, `board.halt`) still answers `who` and sends `hello` with a `halted` flag, but
  ignores `set` and `answer`.
- **Over the internet** (later): the desktop app and the Mujard board forward these lines through the platform's
  sealed serial relay (AES-CTR + HMAC per chunk), never in the clear; `notify` from a board that isn't
  connected to an app goes through the server only when the board has Wi-Fi and HTTPS with certificate checks
  (Phase 8 open item) - never plain HTTP.

## Where each part lives (to build)

| Part | Place |
|---|---|
| Framing, escaping, marker filter in `print`/`log`, the input router, `show`/`plot`/`notify`/`ask`/`control` | `tools/mujard/lang/runtime/mujard_app.h` (+ hooks in `mujard_rt.cpp` print/serial) |
| Generating calls and the `hello`/`control` table | `tools/mujard/lang/codegen.go` (today these give C320) |
| Parser shared by the web app | the web app's app-protocol parser (+ tests with recorded lines) |
| Web dashboard tiles, controls, prompts | the web app's serial page / studio panel |
| Android | the app's telemetry link learns the frames; its dashboard gets show tiles, controls and ask prompts; `notify` goes to the notification centre |
| Desktop | the phone-hub / serial bridge pass the lines through unchanged |
| Simulator | the web simulator shows the same dashboard for a simulated board |

## Telemetry messages (M1 extension, 2026-11-25)

Read-only board → app observations of hardware state, plus one app → board
configuration command. **Disabled by default**: a board emits no telemetry
until the app sends a valid `telemetry` command, and firmware that predates
this extension ignores the command silently (its input router only knows
`who`/`set`/`answer`), so an old board simply never answers - hosts must treat
"no `telemetry` status" as unsupported, not as an error.

Every telemetry message carries `t`, the **device uptime in milliseconds**
(uint32, wraps at ~49.7 days). It is device-generated time for freshness and
ordering, never wall-clock time; the host keeps its own receipt timestamp
beside it. Delivery latency over BLE/Wi-Fi/WAN does not change `t`.

### Size budget (why the entry caps are what they are)

M1 senders keep every message <= 240 bytes; the runtime's `AppOut` actually
stops field text at 236 content bytes (marker + kind + fields, before the
`\n`), so **236 is the hard wire ceiling**. Telemetry fields are fixed-shape,
so the caps below are chosen so that *every* valid message provably fits:

| Kind | Worst-case encoding | Bytes |
|---|---|---|
| `pins` | `\x1FM1 pins\t` (9) + `t` 10 digits + 27 x `\t255:o:-` (8) | 235 |
| `adc` | `\x1FM1 adc\t` (8) + `t` 10 digits + 10 x `\t63:16777215:9999.999` (21) | 228 |
| `event` | `\x1FM1 event\t` (10) + `t` 10 + `\t` + type 24 + `\t` + detail | <= 236 (detail is the only variable field; senders truncate it like any text field) |
| `telemetry` | `\x1FM1 telemetry\t` (13) + `t` 10 + on/off + groups + interval | ~47 |

Readers still accept any M1 line up to **512 bytes** and reject longer ones;
the sender-side 236 ceiling is what keeps a snapshot atomic - a message that
cannot fit is not sent truncated. `volts` is therefore bounded to
`\d{1,4}(\.\d{1,3})?` (0-9999.999, millivolt precision is ample for telemetry
and far beyond what a host displays) so the `adc` worst case above holds for
*every* valid message, not just typical ones.

### `pins` - digital pin snapshot

```
\x1FM1 pins\t<t>\t<pin>:<mode>:<level>\t...
```

- **Always a full snapshot** of every pin the board currently reports - there
  are no deltas in this version. "Reported set" (the pins in the newest
  snapshot) and "observations" (the host's last reading per pin) are
  different things: a pin absent from the newest snapshot leaves the reported
  set but the host keeps its last observation and lets it go stale (by host
  receipt age) rather than clearing it to a guess. A pin that disappears and
  later reappears resumes reporting normally. An *empty* snapshot
  (`pins\t<t>` with no entries) is the explicit "the board now monitors no
  pins" signal: it clears both the reported set and the stored observations.
- Entry `<pin>:<mode>:<level>`:
  - `pin` - integer 0-255 in the board's native numbering (the same numbering
    the host capability tables use).
  - `mode` - `i` input, `o` output, `p` input with pull-up enabled.
  - `level` - `0` low, `1` high, `-` **not readable** (floating, analog-only,
    or a pad the MCU cannot read back).
- `level` is the **pad readback** - what the pin actually reads - never the
  output latch. `o-` means "output whose pad can't be read"; it must not be
  shown as LOW or as the commanded value. An input reading `-` is floating or
  unknown, distinct from a driven `0`.
- Bounds: **0-27 entries** per message (27 is the most that provably fits the
  236-byte wire ceiling - see the size budget; a board that wants to monitor
  more pins selects which ones it reports). Duplicate `pin` in one message,
  `pin` > 255, unknown mode/level -> the whole message is ignored. A board
  reports at most 27 pins; pins it does not report stay `unverified` on the
  host. PWM configuration and measured waveforms are NOT in this kind.

### `adc` - analog readings

```
\x1FM1 adc\t<t>\t<ch>:<raw>[:<volts>]\t...
```

- Also a full snapshot, same replace semantics as `pins` (omitted channels
  keep their last observation and go stale; there is no empty `adc` snapshot -
  a board with nothing to report stops sending `adc` messages).
- Entry `<ch>:<raw>[:<volts>]`:
  - `ch` - ADC channel number, board-native, 0-63.
  - `raw` - unsigned integer ADC counts, 0-16777215.
  - `volts` - optional decimal voltage matching `\d{1,4}(\.\d{1,3})?`,
    present **only** when the board knows the reference and calibration;
    absent otherwise. A channel that cannot be read is omitted entirely -
    never reported as `0`.
- Bounds: **1-10 entries** (10 is the most that provably fits the 236-byte
  wire ceiling - see the size budget; a board selects which channels it
  monitors); duplicate `ch`, `ch` > 63, `raw` > 16777215, a `volts` outside
  the pattern above, or a trailing empty volts field -> the message is
  ignored.

### `event` - device events

```
\x1FM1 event\t<t>\t<type>[\t<detail>]
```

- `type` - `[a-z0-9][a-z0-9-]{0,23}`. Defined types: `boot`, `reset`,
  `watchdog`, `brownout`, `halt`, `resume`. Unknown types are valid and shown
  verbatim so newer firmware stays readable on older hosts.
- `detail` - optional single escaped text field (e.g. a reset source).
- Exactly 2 or 3 fields after the kind; anything else -> ignored.

### `telemetry` - configuration (both directions)

Board -> app status:

```
\x1FM1 telemetry\t<t>\t<on|off>\t<groups>\t<interval_ms>
```

- `groups` - comma-separated subset of `pins`, `adc`, `event` actually
  enabled, or `-` for none. `interval_ms` - the applied minimum interval
  between emissions per group, 0-60000; `0` means the board's own default.
- **Canonical config semantics (both directions):** `groups` always
  describes the *enabled* set. `on` requires at least one group; `off`
  requires none (`-` in a status, `none` in a command) - `off` with groups
  or `on` with `-` is malformed and ignored. Group names are a set:
  duplicates are rejected, order is not significant, and senders emit the
  canonical order `pins,adc,event`. A status message is the authoritative
  current configuration.
- Sent on boot when telemetry support is compiled in, and after every valid
  `telemetry` command.

App -> board command:

```
\x1FM1 telemetry\t<on|off>\t<groups>\t<interval_ms>
```

- `groups` - `all`, `none`, or a comma-separated subset of `pins`, `adc`,
  `event` (`all` is exactly `pins,adc,event`; `none` is the empty set).
  Unknown group names, a bad flag, `on` with no groups, `off` with groups,
  or an interval that is neither `0` (board default) nor 50-60000 ms ->
  the whole command is ignored (same rule as a bad `set`). A valid command
  is acknowledged by a `telemetry` status message; an invalid one gets no
  reply. Hosts encode `off` as `none` and never send groups with `off`.
- **Rate limits (implemented on AVR, ESP32 and RP2040, P2):** the board enforces a minimum
  interval of 50 ms per group and a 250 ms default, emits at most one
  telemetry message per scheduler pass, and never lets telemetry lines run
  back-to-back (>= 20 ms apart). Enabled groups share the passes
  round-robin, so under contention the *effective* spacing of a group can be
  longer than its configured interval - the configured number is a floor,
  not a guarantee of throughput. Telemetry reads are bounded (a handful of
  register reads or ADC conversions per message) and cannot starve the
  program's own work. Families without telemetry support ignore the command
  entirely; hosts treat that as unsupported.

### Board implementation notes (P2)

What each supported family actually reports, so hosts know what to expect:

- **AVR (Uno/Nano, ATmega328P)** reports every pin with a digital function
  (up to the 27-entry cap), in board-native numbering. `mode` comes from the
  port direction and pull-up registers; `level` is the PIN register - the pad
  itself, including for outputs (a driven pin reads what the pad sees, so a
  shorted output reads differently from its latch). All AVR pads are readable,
  so `level` is always `0`/`1`, never `-`.
- **`adc` on AVR** reports channels 0-5 (A0-A5 on the Uno/Nano) every snapshot.
  Each conversion preserves the program's ADMUX reference bits and ADCSRA
  prescaler, restores both registers afterwards, and never raises the
  program's ADC interrupt. `volts` appears only when the reference is the
  AVcc setting and the board's Vcc could be measured; any other reference
  (AREF, internal) reports raw counts alone - volts are never guessed.
- **`event` on AVR** reports the boot event once per boot with the reset
  flags in `detail` (`mcusr=0xNN`): `watchdog` (WDRF), `brownout` (BODF/BORF),
  `reset` (EXTRF) or `boot` otherwise, in that priority order. The flags
  accumulate across resets until something clears MCUSR, so a watchdog
  reset after a power-on still reports `watchdog`.
- **ESP32 (classic ESP32 only)** reports `pins` for the pins the runtime
  itself configured (these cores expose no port-mode registers, so the
  runtime records every `pinMode` it makes; pins the program touched only
  through raw register writes are not reported). `mode` is the tracked
  direction, `level` is `digitalRead`'s pad readback. `adc` reports ADC1
  on GPIO32-39 as raw counts only - ESP32 ADCs need per-chip calibration
  for volts, so `volts` is never emitted, and ADC2 is omitted entirely
  (it shares the radio). S2/S3/C3 variants report `pins`+`event` only.
  `event` maps `esp_reset_reason()` to `boot`/`crash`/`reset`/`watchdog`/
  `brownout` with `detail` = `reason=N` (the raw reason code).
- **RP2040 (Pico and other RP2040/RP2350 boards)** reports `pins` the same
  tracked-mode way and `adc` as raw counts on GPIO26-29 (ADC CH0-CH3),
  volts never emitted. `event` reports `watchdog` when the watchdog's
  reset-reason bit is set, else `boot`, with `detail` = `reason=0xNN`.
- Telemetry state is armed in `app_begin`: a boot always starts disabled
  and sends one `telemetry` status (`off - 0`) after `hello`.

### Snapshot, ordering and freshness rules (host side)

These rules are implemented identically by the web and Android parsers and
are what "full snapshot" means in practice:

- **Reported set vs observations.** Each of `pins`/`adc` has a *reported
  set* - the entries of the newest accepted snapshot - kept separately from
  the *observations*, the last reading stored per pin/channel. An entry
  absent from the newest snapshot leaves the reported set; its observation
  is kept and ages by host receipt time (`at`). Nothing is ever cleared to
  a guess: only an empty `pins` snapshot, a `hello` (new or restarted
  program - `hello` is sent on every boot and in answer to `who`), or a
  board change resets telemetry state.
- **`t` ordering.** `t` is uint32 uptime and wraps (~49.7 days). For each
  timestamped kind (`pins`, `adc`, `telemetry` status) the host keeps the
  `t` of the last accepted message and compares with wrap-aware serial
  arithmetic: incoming `t` is accepted when `(t - last) mod 2^32 < 2^31`
  (this also accepts `t == last`: a duplicate snapshot is idempotent and
  last-write-wins) and rejected when the difference is >= 2^31, i.e. the
  message is older. The ambiguity window is inherent to 32-bit time - a
  reorder spanning more than ~24.8 days of uptime cannot be distinguished,
  which no transport produces in practice. `event` messages are an
  append-only log and are never used for ordering; consumers that need
  order sort by `t`.
- **Reboot/reconnect.** A reboot always produces `hello` (program start),
  which resets all telemetry baselines and observations - post-reboot `t`
  values are small again and must not be compared against pre-reboot
  ones. A reconnect without reboot keeps observations; they simply go stale
  by host receipt age until fresh snapshots arrive. A delayed BLE/WAN
  message therefore cannot overwrite newer state: its `t` is older and the
  whole message is ignored.
- **Board change.** A `hello` whose `hash` differs starts a fresh state
  (all telemetry cleared); same-hash `hello` also clears telemetry because
  uptime may have restarted.

### Compatibility and bounds for the new kinds

- **Old readers** ignore all four kinds (unknown kind -> `null`), exactly like
  the existing `launch` golden case; old `show`/`plot`/`notify`/`control`/
  `ask`/`value` behavior is unchanged.
- **New readers** accept the old kinds unchanged; the golden file holds both.
- **Message size:** every valid telemetry message provably fits the 236-byte
  sender ceiling (size budget above); readers MUST ignore any M1 line longer
  than **512 bytes** - oversized input is rejected, not truncated.
- **Malformed input:** every field is validated; one bad field rejects the
  whole message. Duplicate pins/channels within a message reject it. Missing
  required fields reject it; missing optional fields use the defaults above.
- **Host-side protections (implemented in P1):** the 512-byte line cap,
  per-kind entry caps, field validation, bounded state stores (64 pins /
  32 adc / 50 events, oldest evicted) and `t`-ordering guards above. These
  bound memory and parse cost regardless of what a board sends.
- **Board-side emission limits:** minimum interval 50 ms per group, 250 ms
  default, one message per scheduler pass, >= 20 ms between telemetry
  lines. Implemented on AVR, ESP32 and RP2040 (the runtime's telemetry
  module, host-tested); other families compile it out and ignore the
  command, which hosts already treat as unsupported.
- **Read-only:** none of the new kinds can change program state, move a
  control, or execute anything on the host - they are observations and one
  bounded configuration command.

## Tests (to build)

- Runtime host tests: escaping round trip, the marker can't appear in printed text, `set` clamping, `ask` timeout
  and late answers, `notify` rate limit, `hello` after `who`.
- A golden file of recorded lines that the Go, TypeScript and Kotlin parsers must all read the same way.
- Fuzzing the parsers with random lines (no crash, nothing outside the documented fields accepted).
