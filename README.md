# glenda-wspr

A small, terminal-first WSPR encoder and experimental receive-chain prototype written in pure Go.

The encoder supports WSPR message Types 1, 2 and 3 and writes mono PCM WAV
files. It has no third-party Go dependencies and does not use CGO. The code is
independent of audio devices so that the protocol and file format can be used
on macOS, Linux, FreeBSD, NetBSD and Plan 9/9front.

Message-specific packing is separated from the common 50-bit FEC,
interleaving, synchronisation and 4-FSK modulation pipeline.

## Status

- [x] Type 1 callsign / four-character locator / power packing
- [x] Type 2 compound callsign / power packing
- [x] Type 3 callsign hashing / six-character locator / power packing
- [x] K=32, rate-1/2 convolutional encoding
- [x] WSPR bit interleaving and synchronisation sequence
- [x] Continuous-phase 4-FSK modulation
- [x] Mono signed PCM16 WAV output
- [x] RIFF/WAVE PCM16 mono reader (initial supported subset)
- [x] Symbol-synchronous 4-FSK hard-decision demodulation
- [x] WSPR synchronisation-bit match score
- [x] Coarse automatic timing search over complete WAV recordings
- [x] Coarse centre-frequency search (default 1300..1700 Hz)
- [x] Multi-frequency candidate reporting from the sync pattern
- [x] Soft-decision 4-FSK demodulation using known WSPR sync bits
- [x] Soft-bit deinterleaving
- [x] K=32, rate-1/2 Fano sequential decoding with a bounded cycle budget
- [x] Type 1/2/3 payload unpacking and structural validation
- [x] Local fine timing/frequency refinement around top candidates
- [x] Candidate de-duplication and normalized Fano path-metric reporting
- [ ] Wide-range frequency drift correction
- [ ] Multi-pass decoding and strong-signal subtraction
- [ ] Live audio, CAT and PTT

This is an early development version. Validate generated WAV files with
WSJT-X or another independent WSPR decoder before connecting the output to a
transmitter.

## Build

Requires Go 1.20 or newer. Only the standard library is used.

```sh
go test ./...
go build -o glenda-wspr ./cmd/glenda-wspr
```

Cross-compile examples:

```sh
GOOS=darwin GOARCH=arm64 go build -o glenda-wspr-darwin-arm64 ./cmd/glenda-wspr
GOOS=freebsd GOARCH=amd64 go build -o glenda-wspr-freebsd-amd64 ./cmd/glenda-wspr
GOOS=netbsd GOARCH=386 go build -o glenda-wspr-netbsd-386 ./cmd/glenda-wspr
GOOS=plan9 GOARCH=amd64 go build -o glenda-wspr-plan9-amd64 ./cmd/glenda-wspr
GOOS=plan9 GOARCH=386 go build -o glenda-wspr-plan9-386 ./cmd/glenda-wspr
```

Plan 9/9front support depends on the Go toolchain available for the target
system. A successful cross-build does not by itself prove that the binary
runs correctly on a particular 9front installation.

## Usage

Generate a WSPR Type 1 transmission (selected automatically for a standard
callsign and a four-character locator):

```sh
./glenda-wspr encode -call PD2K -grid JO22 -power 23 -output beacon.wav
```

Generate a Type 2 transmission with a compound callsign and no locator:

```sh
./glenda-wspr encode -call PJ4/K1ABC -power 37 -output type2.wav
```

Generate a Type 3 transmission with a six-character locator:

```sh
./glenda-wspr encode -call PJ4/K1ABC -grid FK52UD -power 37 -output type3.wav
```

Run the initial symbol-demodulation stage on an aligned WAV file:

```sh
./glenda-wspr decode -input beacon.wav
```

For a WAV with leading silence, specify the first WSPR symbol's offset in
seconds. The centre audio frequency can also be overridden:

```sh
./glenda-wspr decode -input recording.wav -offset 2.0 -tone 1500
```

The initial `decode` mode demodulates one symbol-aligned 162-symbol window
when the centre frequency and start offset are known. The `-search` mode scans
the WAV for coarse WSPR candidates, using the known sync pattern and a
frequency range (default 1300..1700 Hz) with a 0.7324 Hz search grid. It tests
coarse start offsets every 100 ms by default, locally refines the highest-ranked
candidates around their timing and frequency estimates, then applies
soft-decision demodulation, inverse interleaving, Fano sequential decoding and
Type 1/2/3 payload validation to each retained candidate. Candidates that do not produce
a structurally valid 50-bit payload are not reported as decoded messages.

Example for a real recording:

```sh
./glenda-wspr decode -input testwavs/170821_1642.wav -search
```

This is an early WSPR decoder, not yet a full-strength replacement for
WSJT-X. Acquisition is still coarse: it uses 24 sync symbols, a 100 ms timing
step and a 0.7324 Hz frequency grid by default. Up to 24 candidates are
retained, locally refined (default ±50 ms / ±0.4 Hz) using 24 sync symbols,
and verified against all 162 sync symbols. Candidate duplicates are suppressed
using time and frequency proximity. Candidates are then decoded with soft
decisions and a bounded Fano search. There is not yet wide-range drift correction,
multi-pass decoding or successive interference cancellation. Some real signals may therefore be
missed until those stages are implemented. Input must be mono PCM16 WAV at
12,000 samples/second. The Fano search has a finite work budget to keep runtimes
bounded on slower targets such as Plan 9/9front systems.

Use `-type 1`, `-type 2` or `-type 3` to select a format explicitly. The
default `-type auto` chooses Type 3 for a six-character locator, Type 2 for a
compound callsign without a locator, and Type 1 otherwise.

Write a WAV stream to standard output (diagnostics remain on standard error):

```sh
./glenda-wspr encode -call PD2K -grid JO22 -power 23 -output - > beacon.wav
```

Options:

- `-call`: standard callsign for Type 1, Type 2-compatible compound callsign, or a 3-to-12-character alphanumeric/compound callsign to hash for Type 3
- `-type`: `auto`, `1`, `2` or `3`
- `-grid`: four-character Maidenhead locator for Type 1; six-character locator for Type 3; omit for Type 2
- `-power`: integer transmit power from 0 through 60 dBm
- `-output`: WAV filename, or `-` for standard output
- `-tone`: centre audio frequency in Hz; default `1500`
- `-amplitude`: PCM amplitude from greater than zero to `1.0`; default `0.75`

The output is mono, signed 16-bit PCM at 12,000 samples/second. It contains
162 symbols, each 8,192 samples long, for a total duration of 110.592 seconds.
The four tones are spaced by 12,000/8,192 Hz (about 1.46484 Hz). The default
centre frequency is 1500 Hz; the four tones are placed symmetrically around it
at 1497.803, 1499.268, 1500.732 and 1502.197 Hz.

The `-power` value is mapped to a representable WSPR power level by the
protocol correction table. The program prints both the requested and encoded
power values. Type 2 supports one-to-three-character prefixes, one-character
alphanumeric suffixes and numeric suffixes `/10` through `/99`. Type 3 uses
the WSJT-X callsign hash (15 bits, lookup3 seed 146) and a six-character
Maidenhead locator. A Type 3 hash is not itself a callsign announcement; a
receiver without a corresponding hash-table entry may display an unknown-call
placeholder.

## Encoder tests

Type 3 callsign-hash golden vectors are stored in
`internal/wspr/testdata/type3_hash_vectors.json`. They were generated independently with a standalone C reference harness
matching the `nhash()` implementation shipped with WSJT-X 2.7.0
(`lib/wsprd/nhash.c`), using the WSPR seed 146 and the low 15 bits of the
result. The tests cover ordinary and compound callsigns, normalization, and
placement of the reference hash in the Type 3 payload. The reference source is
available at <https://sources.debian.org/src/wsjtx/2.7.0~rc6%2Bdfsg-1~bpo12%2B1/lib/wsprd/nhash.c/>.

Run all Go tests, including the exact Type 1 symbol vector and Type 2/3
packing/hash tests:

```sh
go test ./...
go test ./internal/wspr -count=1 -v
```

On macOS with WSJT-X installed, run the offline end-to-end matrix. It asks
`wsprd` to decode generated WAV files for Types 1, 2 and 3:

```sh
./scripts/test-encoder-wsprd.sh
```

Run the receive-chain smoke test. It checks aligned symbol demodulation and
the automatic timing/frequency search on a generated WAV:

```sh
./scripts/test-decoder-symbols.sh
```

`test-encoder-wsprd.sh` defaults to `/Applications/wsjtx.app/Contents/MacOS/wsprd`;
set `WSPR_DECODER=/path/to/wsprd` if it is installed elsewhere. The default
WSPR dial frequency is 14.0956 MHz; override it with `WSPR_DIAL_MHZ` if needed.
These tests do not transmit RF. For Type 3, a decoder without a previously
learned callsign hash may show an unknown-call placeholder; the test checks
the decoded six-character locator and power instead. The separate
`test-decoder-symbols.sh` does not require WSJT-X. It exercises only synthetic
signals; use the local Zenodo recordings in `testwavs/` for real-world search
experiments (keep those WAV files out of Git).

Type 1 callsign validation checks the six-character WSPR field layout. Type 2
accepts supported compound-call forms only; it does not check whether a
callsign has been issued by a licensing authority.

## Protocol references

- [ARRL: WSPR basic specifications](https://www.arrl.org/wspr)
- [WSJT-X User Guide: WSPR and protocol description](https://wsjtx.github.io/wsjtx/guide-full.html)
- [WSPR Type 1 encoding example (Robert Östling, SM0YSR)](https://github.com/robertostling/wspr-tools/blob/master/encode.py)
- [WSJT-X WSPR Type 1/2/3 message packing](https://wsjt.sourceforge.io/wsjtx-main_en.html)

## Scope and safety

The encoder creates audio files and the experimental decoder analyzes WAV
files. The program does not key a transmitter or check band plans, station
privileges, RF output power, duty cycle, or local operating rules. Review the
WAV file and your station configuration before using it on air.

## Decoder refinement and benchmark

`-max-candidates` controls how many candidates are acquired, locally refined
and passed to FEC/payload decoding. It accepts values from 1 through 200 and
defaults to 24. For example, compare the same recording with 8, 16 and 24
candidates:

```sh
./glenda-wspr decode -input testwavs/170821_1642.wav -search -max-candidates 24
```

Defaults for local refinement are a 50 ms timing radius with 25 ms steps and
a 0.4 Hz frequency radius with 0.2 Hz steps. Refinement uses 24 sync symbols
for its local score, then verifies each retained candidate against all 162
sync symbols. Candidate de-duplication defaults to 4.5 Hz and 2 seconds so
nearby FFT-bin aliases are merged without merging a later WSPR slot.

Candidates are ranked using a heuristic quality score based on four signal
measurements: full-sync energy, mean tone confidence, frequency support across
the coarse timing scan, and the normalized Fano path metric when the Fano
search completes. Structural payload validation also contributes to the score.
It is a sorting aid, not a probability or proof that a transmission is genuine.
Frequency support indicates how consistently a frequency bin produced a
usable candidate across coarse timing positions.
The Fano path metric is reported per convolutional input step (81 trellis
steps for WSPR); it is only comparable when using the same decoder and LLR
scaling. Even a structurally valid payload remains `UNCONFIRMED` until it is
matched against an independent reference.

For machine-readable output, use:

```sh
./glenda-wspr decode -input testwavs/170821_1642.wav -search -json
```

The benchmark runner automatically compares candidate limits 8, 16 and 24
against precomputed `wsprd` reference logs. It reports confirmed matches,
missed reference messages, all candidate measurements (including rejected
candidates and matched candidates), and elapsed time per candidate limit.
Keep the original WAV recordings locally in `testwavs/` and commit the small
reference text files under `testdata/reference/`:

```sh
./scripts/benchmark-decoder.sh
```

Optional directories can be supplied explicitly:

```sh
./scripts/benchmark-decoder.sh testwavs testdata/reference
```

The benchmark requires Python 3 but no third-party Python packages. It uses
the 14.0956 MHz dial-frequency reference by default; override it with
`WSPR_DIAL_MHZ` (for example `WSPR_DIAL_MHZ=14.0956`).
The default frequency matching tolerance is 5 Hz and can be changed with
`WSPR_BENCH_FREQ_TOLERANCE_HZ`. Set `WSPR_BENCH_CANDIDATE_LIMITS=8,16,24`
to change the comparison set, or use `WSPR_BENCH_MAX_CANDIDATES=24` to run a
single limit. Set `WSPR_BENCH_OUTPUT=benchmark.json` to save a detailed JSON
report. Reference matches are called `confirmed` only in the
context of this dataset comparison. Glenda-only decodes are reported as
unmatched, not automatically classified as false positives, because the
reference decoder may itself miss weak or unusual signals.

Test the benchmark parser and matching logic with:

```sh
python3 scripts/test-benchmark-decoder.py
```
