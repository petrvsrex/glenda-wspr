# glenda-wspr

A small, terminal-first WSPR encoder and decoder written in pure Go.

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
- [x] Incremental PCM16 audio-level metrics and configurable 0..100 input-level score
- [x] Common block-oriented mono PCM16 source interface
- [x] Streaming RIFF/WAVE PCM16 reader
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
- [x] Native wsprd-style channelization, spectrum acquisition and synchronization
- [x] Noncoherent block demodulation and Fano decoding
- [x] Coherent signal subtraction and iterative multi-pass decoding
- [x] CLI selection and side-by-side JSON comparison of legacy and native decoders
- [x] Validate native wsprd decoder against the 66-recording WSJT-X reference corpus (869/895 reference messages; 97.1%)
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

Inspect the levels of a mono signed PCM16 WAV recording. This command accepts
any sample rate supported by the WAV reader; unlike the WSPR decoder, it does
not require 12,000 samples/second:

```sh
./glenda-wspr inspect -input recording.wav
./glenda-wspr inspect -input recording.wav -target-rms-dbfs -18
./glenda-wspr inspect -input recording.wav -json
```

The inspection report includes a simple input-level score from 0 to 100:
50 means the measured RMS is at the configured target; lower scores mean
quieter audio and higher scores mean louder audio. By default the target is
-24 dBFS. This is a provisional reference, not a universal optimum; calibrate
it against actual receiver recordings. Use `-target-rms-dbfs` to change it.
The scale maps 24 dB below the target to 0 and 24 dB above it to 100, clamping
values outside that range. Scores from 45 through 55 are labelled near target.

Peak and RMS are also reported in dBFS. The JSON report includes the score,
target, status, linear full-scale amplitudes, signed DC offset in full-scale
units, and the ratio of samples exactly at either PCM16 endpoint. That ratio
detects digital full-scale hits; it is not a measure of analogue distortion.
Audio input is represented by a small `audio.PCM16Source` interface that
supplies mono signed PCM16 samples in blocks. The WAV implementation scans the
RIFF chunks and reads the data chunk incrementally; `inspect` measures levels
without loading the complete recording into memory. The existing decoder
algorithms still operate on complete sample slices, so the CLI currently
collects blocks into a bounded in-memory recording at that compatibility
boundary. A future live-audio source can implement the same interface without
changing the meter or the source-processing loop.

The score measures input level only, not SNR or WSPR decoding quality.

The native Go port of the WSJT-X `wsprd` receive chain can decode a complete
mono PCM16 recording automatically. It performs channelization, spectrum
acquisition, coarse and fine synchronization, soft demodulation, Fano decoding,
and up to three passes with coherent signal subtraction:

```sh
./glenda-wspr decode -input testwavs/170821_1642.wav
```

The native decoder accepts mono, signed PCM16 WAV at 12,000 samples/second. It
searches the WSPR-2 channel centred at 1500 Hz and is the default decoder.
Against the 66-recording WSJT-X reference corpus, it matched 869 of 895
reference messages (97.1%); 26 reference messages were missed. It also
produced 21 additional valid payloads absent from the reference logs. Those
additional payloads have not been independently classified as false positives.

The previous experimental decoder remains available as `legacy` for
diagnostics. Select it explicitly; it retains both the aligned one-window
mode and the earlier full-recording search:

```sh
./glenda-wspr decode -input beacon.wav -decoder legacy
./glenda-wspr decode -input recording.wav -decoder legacy -search -json
```

To run both decoders on the same recording and receive one combined JSON
report:

```sh
./glenda-wspr decode -input recording.wav -decoder compare -json > comparison.json
```

The native decoder's acquisition pool and default fine-sync limit are both
200, so every acquired candidate can receive fine synchronization, matching
wsprd's candidate-processing scope. Use `-wsprd-max-fine-candidates` to impose
an optional lower cap for slower targets. A lower cap ranks hypotheses by
coarse sync before fine synchronization and can reduce sensitivity. The
default receive loop follows three passes: single-symbol detection in the
first two passes, then the deep block-search pass (blocks 1, 2 and 3 plus
one-symbol bit-metric mode). Each block trial uses the upstream timing-jitter
sequence unless quick mode is selected:

```sh
./glenda-wspr decode -input recording.wav -decoder wsprd \
  -wsprd-candidates 200 -wsprd-passes 3
```

For a faster, less-sensitive run, add `-wsprd-max-fine-candidates 24`.

Use `-wsprd-wideband` for the wider +/-150 Hz acquisition range,
`-wsprd-more-candidates` for the additional every-third-bin candidate search
used by the upstream `wsprd -d` option, and `-wsprd-quick` to disable timing
jitter for a faster, less-sensitive diagnostic run. The Fano decoder budget can
be changed with `-wsprd-fano-max-cycles-per-bit` (default `10000` iterations
per input bit). Lower values can shorten difficult or unsuccessful decode
attempts, but may also stop weak-signal decodes before they complete. The
default preserves the existing wsprd-compatible limit. Do not use quick mode for
the representative benchmark. Decoded messages are marked UNCONFIRMED until
matched against an independent reference log or another receiver. The JSON
report includes every acquired candidate and block/jitter trial, pass-specific
drift and sync settings, Fano diagnostics, and elapsed time.

For a new representative measurement, use the full 66-file WAV corpus and its
precomputed WSJT-X reference logs with the native decoder. Candidate limits
refer to the fine-sync shortlist per pass, not the 200-entry spectral
acquisition pool. To compare Fano budgets, pass for example
`--fano-max-cycles-per-bit 2000` to `scripts/benchmark-decoder.py`; the
benchmark summary records the selected limit:

```sh
WSPR_BENCH_DECODER=wsprd WSPR_BENCH_CANDIDATE_LIMITS=200 \
  WSPR_BENCH_OUTPUT=benchmark-wsprd.json ./scripts/benchmark-decoder.sh
```

The 200-candidate run is the default fine-sync behaviour and is the
appropriate baseline for comparison with upstream `wsprd`. It can take
considerably longer because full timing-jitter recovery is enabled. For a sensitivity/cost curve, use
`WSPR_BENCH_CANDIDATE_LIMITS=8,16,24`. `both` can still be used to compare
the native decoder with the legacy experiment, but it does not replace the
WSJT-X reference-log comparison.

`benchmark.json`, `testwavs/`, and generated binaries should remain outside Git.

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

Run the legacy receive-chain smoke test. It checks aligned symbol
demodulation and automatic timing/frequency search on a generated WAV:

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

## Decoder validation and benchmark

The native `wsprd` decoder is the default implementation. Its detection
performance was measured against the 66-recording corpus and precomputed
WSJT-X reference logs: 869 of 895 reference messages matched (97.1%), with
26 missed reference messages and 21 additional valid payloads not present in
the reference logs. Unmatched valid payloads are not automatically treated as
false positives.

To repeat the full-corpus measurement, run
`WSPR_BENCH_DECODER=wsprd` and
`WSPR_BENCH_CANDIDATE_LIMITS=200`. The latter controls the fine-synchronization
shortlist, not the 200-entry spectral acquisition capacity. For a
sensitivity/cost curve, use candidate limits 8, 16 and 24. The benchmark JSON
records candidate classifications, block/jitter trials, pass statistics,
reference matches, misses, unmatched payloads and elapsed time. Use
`WSPR_BENCH_DECODER=legacy` or `both` only when explicitly comparing the
previous experimental decoder.
