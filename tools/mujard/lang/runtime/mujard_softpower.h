// use mujard.softpower - a laptop-style power button (spec 10.4): hold the watched pin for hold_time and
// 'on softpower.off' fires; softpower.sleep() then powers the chip down until the next press.
// This is a deep sleep, not a power cut: the board stays powered, 'at start' runs again on waking, and
// board.reset_reason is 'wake' where the chip can tell (spec 6.10). Boards that can't wake on a pin
// degrade to a timed sleep or a restart - the compiler reports which as softpower.sleep_mode.
#pragma once
#include "mujard_rt.h"

namespace mujard {

class SoftPower {
public:
    /** Arm the hold-to-off button: an input device, usually 'as input pullup' (active low). */
    void watch(Input* pin) { pin_ = pin; }

    /** True once per completed hold - the 'on softpower.off' event reads this on every loop pass. */
    bool off() { return pin_ != nullptr && pin_->held(hold_time); }

    /** The watched pin's number for the wakeup, or -1 when nothing is watched. */
    int8_t wake_pin() const { return pin_ ? (int8_t)pin_->pin() : (int8_t)-1; }

    /** The level the wire sits at while the button is pressed: LOW on a pullup (active-low) input. */
    bool wake_low() const { return pin_ != nullptr && pin_->activeLow(); }

    /** Power down until the next press on the watched pin, or for at most t when t > 0 (spec 6.10).
     *  Does not return. Waits - bounded - for the button's release first: the wake is a level, and a
     *  still-held button would wake the chip the instant it sleeps. */
    void sleep(Time t) {
        if (pin_ != nullptr && pin_->read()) {
            Time deadline = now() + 10000000;  // 10 s: a stuck button can't hold the sleep off forever
            while (pin_->read() && now() < deadline) {
                tick();      // the pin's debounce sees the release (and the watchdog gets fed)
                delay(1);    // ~1 ms: on a PC test this is what moves the simulated clock
            }
        }
        int8_t p = wake_pin();
#if defined(ARDUINO_ARCH_ESP32) || defined(ARDUINO_ARCH_AVR)
        // t <= 0 means "until the next press". A pin that can't wake this chip (W624) would leave the
        // board asleep for good, so it sleeps a timed hour instead and comes back on its own.
        if (t <= 0 && !power_wake_capable(p)) t = 3600000000LL;
#endif
        power_deep_sleep(t, p, wake_low() ? LOW : HIGH);
    }

    Input* pin_ = nullptr;
    Time hold_time = 2000000;  // 2 s, in microseconds (spec 10.4)
};

static SoftPower softpower_rt;

}  // namespace mujard
