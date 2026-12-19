// ota every <time> (spec Appendix A, over-the-air updates): the board asks the account's server now and then whether its owner
// sent it a newer build of THIS program, and installs it only after checking it itself.
//
// The build gives the board four secrets (backend src/Ota.php): MUJARD_OTA_URL (ota-device.php), MUJARD_OTA_KEY (this board's own
// key, sent only in a header over a certificate-checked https connection), MUJARD_OTA_PUBKEY (the account's ECDSA P-256 public key,
// an uncompressed point in hex) and MUJARD_OTA_VERSION (this firmware's number). A build without them (a local build, the PC tests)
// compiles this to nothing.
//
// An update is installed only when ALL of these hold - otherwise the board keeps running the program it has and says why:
//   - the offered version is higher than MUJARD_OTA_VERSION (no going back);
//   - the download is exactly the announced size and hashes (SHA-256) to the announced value;
//   - the ECDSA signature over SHA-256(image || version as 4 big-endian bytes) checks out with MUJARD_OTA_PUBKEY;
// and only then is the new image marked to boot (ESP32/ESP8266/Pico W updaters keep the old one until that moment).
// Checking pauses the program for at most a few seconds; installing pauses it until the board restarts into the new program.
#pragma once
#include "mujard_http.h"

#if defined(MUJARD_OTA_URL) && defined(MUJARD_OTA_KEY) && defined(MUJARD_OTA_PUBKEY) && defined(MUJARD_OTA_VERSION) && !defined(MUJARD_HOST_TEST) && \
    (defined(ARDUINO_ARCH_ESP32) || defined(ARDUINO_ARCH_ESP8266) || (defined(ARDUINO_ARCH_RP2040) && !defined(ARDUINO_ARCH_MBED)))
#define MUJARD_OTA_ACTIVE 1
#if defined(ARDUINO_ARCH_ESP32)
#include <Update.h>
#include "mbedtls/sha256.h"
#include "mbedtls/ecdsa.h"
#include "mbedtls/ecp.h"
#include "mbedtls/bignum.h"
#else
#include <Updater.h>
#include <bearssl/bearssl.h>
#endif
#endif

namespace mujard {

#if defined(MUJARD_OTA_ACTIVE)

/** SHA-256 over the stream, on whichever crypto library the core has. */
struct OtaSha {
#if defined(ARDUINO_ARCH_ESP32)
    mbedtls_sha256_context c;
    void begin() { mbedtls_sha256_init(&c); mbedtls_sha256_starts(&c, 0); }
    void add(const uint8_t* p, size_t n) { mbedtls_sha256_update(&c, p, n); }
    void out(uint8_t d[32]) { mbedtls_sha256_finish(&c, d); mbedtls_sha256_free(&c); }
    void copyTo(OtaSha& o) const { mbedtls_sha256_init(&o.c); mbedtls_sha256_clone(&o.c, &c); }
#else
    br_sha256_context c;
    void begin() { br_sha256_init(&c); }
    void add(const uint8_t* p, size_t n) { br_sha256_update(&c, p, n); }
    void out(uint8_t d[32]) { br_sha256_out(&c, d); }
    void copyTo(OtaSha& o) const { o.c = c; }
#endif
};

static int ota_hex(char c) {
    return c >= '0' && c <= '9' ? c - '0' : c >= 'a' && c <= 'f' ? c - 'a' + 10 : c >= 'A' && c <= 'F' ? c - 'A' + 10 : -1;
}

/** Hex text -> bytes; false unless it is exactly n bytes of hex. */
static bool ota_unhex(const char* s, uint8_t* out, size_t n) {
    if (strlen(s) != n * 2) return false;
    for (size_t i = 0; i < n; i++) {
        int a = ota_hex(s[2 * i]), b = ota_hex(s[2 * i + 1]);
        if (a < 0 || b < 0) return false;
        out[i] = (uint8_t)(a * 16 + b);
    }
    return true;
}

/** Base64 -> bytes; the decoded length, or 0 when it isn't base64 or doesn't fit. */
static size_t ota_unbase64(const char* s, uint8_t* out, size_t cap) {
    uint32_t acc = 0;
    int bits = 0;
    size_t n = 0;
    for (; *s && *s != '='; s++) {
        char c = *s;
        int v = c >= 'A' && c <= 'Z' ? c - 'A' : c >= 'a' && c <= 'z' ? c - 'a' + 26 : c >= '0' && c <= '9' ? c - '0' + 52 : c == '+' ? 62 : c == '/' ? 63 : -1;
        if (v < 0) return 0;
        acc = (acc << 6) | (uint32_t)v;
        bits += 6;
        if (bits >= 8) {
            bits -= 8;
            if (n >= cap) return 0;
            out[n++] = (uint8_t)(acc >> bits);
        }
    }
    return n;
}

/** The value of "key" in a small flat JSON object: a string's text or a bare number/true/false. False when missing. */
static bool ota_field(const char* json, const char* key, char* out, size_t cap) {
    char pat[24];
    snprintf(pat, sizeof pat, "\"%s\":", key);
    const char* p = strstr(json, pat);
    if (!p || cap == 0) return false;
    p += strlen(pat);
    while (*p == ' ') p++;
    bool str = *p == '"';
    if (str) p++;
    size_t n = 0;
    for (; *p && (str ? *p != '"' : (*p != ',' && *p != '}' && *p != ' ')); p++) {
        if (*p == '\\' && str && p[1]) p++;  // the values the server sends (hex, base64, digits) never need escapes
        if (n + 1 >= cap) return false;
        out[n++] = *p;
    }
    out[n] = 0;
    return !str || *p == '"';
}

/** A DER ECDSA signature (SEQUENCE { INTEGER r, INTEGER s }) as 32-byte r and s. */
static bool ota_der_rs(const uint8_t* d, size_t n, uint8_t r[32], uint8_t s[32]) {
    if (n < 8 || d[0] != 0x30 || d[1] != n - 2) return false;
    size_t i = 2;
    uint8_t* parts[2] = {r, s};
    for (int k = 0; k < 2; k++) {
        if (i + 2 > n || d[i] != 0x02) return false;
        size_t len = d[i + 1];
        i += 2;
        if (i + len > n || len == 0 || len > 33) return false;
        const uint8_t* v = d + i;
        size_t vl = len;
        while (vl > 32 && *v == 0) v++, vl--;
        if (vl > 32) return false;
        memset(parts[k], 0, 32);
        memcpy(parts[k] + (32 - vl), v, vl);
        i += len;
    }
    return i == n;
}

/** The ECDSA P-256 check of a SHA-256 digest against the baked-in public key. */
static bool ota_verify(const uint8_t digest[32], const uint8_t* der, size_t derLen) {
    uint8_t pub[65], r[32], s[32];
    if (!ota_unhex(MUJARD_OTA_PUBKEY, pub, sizeof pub) || pub[0] != 0x04 || !ota_der_rs(der, derLen, r, s)) return false;
#if defined(ARDUINO_ARCH_ESP32)
    mbedtls_ecp_group grp;
    mbedtls_ecp_point q;
    mbedtls_mpi mr, ms;
    mbedtls_ecp_group_init(&grp);
    mbedtls_ecp_point_init(&q);
    mbedtls_mpi_init(&mr);
    mbedtls_mpi_init(&ms);
    bool ok = mbedtls_ecp_group_load(&grp, MBEDTLS_ECP_DP_SECP256R1) == 0 && mbedtls_ecp_point_read_binary(&grp, &q, pub, sizeof pub) == 0 &&
              mbedtls_ecp_check_pubkey(&grp, &q) == 0 && mbedtls_mpi_read_binary(&mr, r, 32) == 0 && mbedtls_mpi_read_binary(&ms, s, 32) == 0 &&
              mbedtls_ecdsa_verify(&grp, digest, 32, &q, &mr, &ms) == 0;
    mbedtls_mpi_free(&ms);
    mbedtls_mpi_free(&mr);
    mbedtls_ecp_point_free(&q);
    mbedtls_ecp_group_free(&grp);
    return ok;
#else
    uint8_t raw[64];
    memcpy(raw, r, 32);
    memcpy(raw + 32, s, 32);
    br_ec_public_key pk;
    pk.curve = BR_EC_secp256r1;
    pk.q = pub;
    pk.qlen = sizeof pub;
    // the "default" picks are what every BearSSL build ships (the ESP8266 core leaves out the i31 code)
    return br_ecdsa_vrfy_raw_get_default()(br_ec_get_default(), digest, 32, &pk, raw, sizeof raw) == 1;
#endif
}

/** One request to ota-device.php with the board key in its header. Leaves the connection at the start of the body. */
struct OtaConn {
    WiFiClient* c = nullptr;
    int status = -1;
    long length = -1;
    ~OtaConn() { close(); }
    void close() {
        if (c) {
            c->stop();
            delete c;
            c = nullptr;
        }
    }
    bool open(bool post, const char* query, const char* body) {
        const char* url = MUJARD_OTA_URL;
        bool secure = strncmp(url, "https://", 8) == 0;
        const char* rest = url + (secure ? 8 : 7);
        const char* slash = strchr(rest, '/');
        if (!secure || !slash) return false;  // the board key only ever travels over a checked https connection
        char host[96];
        size_t hl = (size_t)(slash - rest);
        uint16_t port = 443;
        const char* colon = (const char*)memchr(rest, ':', hl);
        if (colon) {
            port = (uint16_t)strtol(colon + 1, nullptr, 10);
            hl = (size_t)(colon - rest);
        }
        if (hl == 0 || hl >= sizeof host) return false;
        memcpy(host, rest, hl);
        host[hl] = 0;
        const char* why = nullptr;
        c = http_client(true, &why);
        if (!c) return false;
        c->setTimeout(5000);
#if defined(ARDUINO_ARCH_ESP32)
        if (!c->connect(host, port, 4000)) return false;
#else
        if (!c->connect(host, port)) return false;
#endif
        c->print(post ? "POST " : "GET ");
        c->print(slash);
        c->print(query);
        c->print(" HTTP/1.0\r\nHost: ");
        c->print(host);
        c->print("\r\nX-Mujard-Ota-Key: " MUJARD_OTA_KEY "\r\nConnection: close\r\n");
        if (post) {
            c->print("Content-Type: application/json\r\nContent-Length: ");
            c->print((int)strlen(body));
            c->print("\r\n\r\n");
            c->print(body);
        } else {
            c->print("\r\n");
        }
        // status line and headers
        char line[160];
        bool first = true;
        for (;;) {
            size_t n = c->readBytesUntil('\n', line, sizeof line - 1);
            if (n == 0 && !c->connected() && !c->available()) return false;
            line[n] = 0;
            if (n && line[n - 1] == '\r') line[--n] = 0;
            if (first) {
                const char* sp = strchr(line, ' ');
                status = sp ? atoi(sp + 1) : -1;
                first = false;
            } else if (n == 0) {
                return status > 0;
            } else if (strncasecmp(line, "Content-Length:", 15) == 0) {
                length = atol(line + 15);
            }
        }
    }
    /** The whole (small) body as text. */
    size_t text(char* out, size_t cap) {
        size_t n = c ? c->readBytes(out, cap - 1) : 0;
        out[n] = 0;
        return n;
    }
};

static void ota_report(long version, bool ok, const char* why) {
    char body[200];
    snprintf(body, sizeof body, "{\"version\":%ld,\"ok\":%s,\"detail\":\"%s\"}", version, ok ? "true" : "false", why);
    OtaConn r;
    r.open(true, "?action=report", body);
}

/** Download, check and install one offered update. Returns the reason when it didn't install (nullptr: never returns - it restarted). */
static const char* ota_install(long version, long size, const char* shaHex, const char* sigB64, const char* token) {
    uint8_t want[32], der[80];
    size_t derLen = ota_unbase64(sigB64, der, sizeof der);
    if (!ota_unhex(shaHex, want, sizeof want) || derLen == 0) return "the update's details were not valid";
    char query[96];
    snprintf(query, sizeof query, "?action=download&t=%s", token);
    OtaConn d;
    if (!d.open(false, query, nullptr) || d.status != 200) return "could not download the update";
    if (d.length != size) return "the download was not the announced size";
    if (!Update.begin((size_t)size)) return "not enough room on the board for the update";
    OtaSha sha;
    sha.begin();
    uint8_t buf[1024];
    long got = 0;
    unsigned long last = millis();
    while (got < size) {
        int avail = d.c->available();
        if (avail <= 0) {
            if (!d.c->connected() || millis() - last > 15000) break;
            delay(2);
            continue;
        }
        size_t want_n = size - got < (long)sizeof buf ? (size_t)(size - got) : sizeof buf;
        size_t n = d.c->read(buf, want_n < (size_t)avail ? want_n : (size_t)avail);
        if (n == 0) continue;
        sha.add(buf, n);
        if (Update.write(buf, n) != n) break;
        got += (long)n;
        last = millis();
        yield();
    }
    const char* why = nullptr;
    uint8_t imageDigest[32], signedDigest[32];
    if (got != size) {
        why = "the download stopped early";
    } else {
        OtaSha withVersion;
        sha.copyTo(withVersion);
        uint8_t v[4] = {(uint8_t)(version >> 24), (uint8_t)(version >> 16), (uint8_t)(version >> 8), (uint8_t)version};
        withVersion.add(v, 4);
        withVersion.out(signedDigest);
        sha.out(imageDigest);
        if (memcmp(imageDigest, want, 32) != 0) why = "the download did not match its hash";
        else if (!ota_verify(signedDigest, der, derLen)) why = "the signature did not check out";
    }
    if (why) {
#if defined(ARDUINO_ARCH_ESP32)
        Update.abort();
#endif
        return why;  // ESP8266 / Pico W: without end() nothing is marked to boot
    }
    d.close();
    if (!Update.end(true)) return "the board could not finish writing the update";
    delay(200);
#if defined(ARDUINO_ARCH_RP2040)
    rp2040.reboot();
#else
    ESP.restart();
#endif
    return nullptr;
}

/** Checks on its period (the first time a minute after Wi-Fi comes up) and installs what it finds. */
struct OtaRunner : Ticked {
    unsigned long periodMs = 3600000UL;
    unsigned long nextAt = 0;
    bool armed = false;
    void tick(Time t) override {
        (void)t;
        if (halted() || !net_up()) {
            armed = false;
            return;
        }
        unsigned long ms = millis();
        if (!armed) {
            armed = true;
            nextAt = ms + 60000UL;
            return;
        }
        if ((long)(ms - nextAt) < 0 || http_busy()) return;
        nextAt = ms + periodMs;
        long running = atol(MUJARD_OTA_VERSION);
        char query[48], body[700];
        snprintf(query, sizeof query, "?action=check&v=%ld", running);
        OtaConn c;
        if (!c.open(false, query, nullptr) || c.status != 200) return;  // offline, paced or refused: try again next period
        c.text(body, sizeof body);
        c.close();
        char upd[8], ver[16], size[16], sha[72], sig[120], token[72];
        if (!ota_field(body, "update", upd, sizeof upd) || strcmp(upd, "true") != 0) return;
        if (!ota_field(body, "version", ver, sizeof ver) || !ota_field(body, "size", size, sizeof size) || !ota_field(body, "sha256", sha, sizeof sha) ||
            !ota_field(body, "signature", sig, sizeof sig) || !ota_field(body, "token", token, sizeof token))
            return;
        long version = atol(ver);
        if (version <= running) {
            ota_report(version, false, "the offered version is not newer than the one running");
            return;
        }
        const char* why = ota_install(version, atol(size), sha, sig, token);
        if (why) ota_report(version, false, why);
    }
};
static OtaRunner ota_runner;

/** ota every <time>: how often to check (at least a minute). */
inline void ota_every(Time period) {
    unsigned long ms = (unsigned long)(period / 1000);
    ota_runner.periodMs = ms < 60000UL ? 60000UL : ms;
}

#else

/** A build without the server's OTA secrets (a local build, the PC tests, a board that can't update itself): nothing to do. */
inline void ota_every(Time period) { (void)period; }

#endif

}  // namespace mujard
