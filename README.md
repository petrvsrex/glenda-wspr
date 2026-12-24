# glenda-wspr

A small, terminal-first WSPR utility written in pure Go.

The first development version implements **WSPR Type 1 encoding to WAV**. It
has no third-party Go dependencies and does not use CGO. The code is kept
independent of audio devices so that the protocol and file format can be used
on macOS, Linux, FreeBSD, NetBSD and Plan 9/9front.

## Status

- [x] Type 1 callsign / locator / power packing
- [x] K=32, rate-1/2 convolutional encoding
- [x] WSPR bit interleaving and synchronisation sequence
- [x] Continuous-phase 4-FSK modulation
- [x] Mono signed PCM16 WAV output
- [ ] WAV input and WSPR decoder
- [ ] Live audio, CAT and PTT
- [ ] Type 2 and Type 3 messages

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

Generate a WSPR Type 1 transmission:

```sh
./glenda-wspr encode -call PD2K -grid JO22 -power 23 -output beacon.wav
```

Write the WAV stream to standard output (diagnostics remain on standard error):

```sh
./glenda-wspr encode -call PD2K -grid JO22 -power 23 -output - > beacon.wav
```

Options:

- `-call`: standard callsign representable by a Type 1 message
- `-grid`: four-character Maidenhead locator, for example `JO22`
- `-power`: integer transmit power from 0 through 60 dBm
- `-output`: WAV filename, or `-` for standard output
- `-tone`: lowest audio tone in Hz; default `1500`
- `-amplitude`: PCM amplitude from greater than zero to `1.0`; default `0.75`

The output is mono, signed 16-bit PCM at 12,000 samples/second. It contains
162 symbols, each 8,192 samples long, for a total duration of 110.592 seconds.
The four tones are spaced by 12,000/8,192 Hz (about 1.46484 Hz). The default
lowest tone is 1500 Hz; the other tones are one, two and three tone spacings
above it.

The `-power` value is mapped to a representable WSPR power level by the
protocol correction table. The program prints both the requested and encoded
power values.

## Protocol references

- [ARRL: WSPR basic specifications](https://www.arrl.org/wspr)
- [WSJT-X User Guide: WSPR and protocol description](https://wsjtx.github.io/wsjtx/guide-full.html)
- [WSPR Type 1 encoding example (Robert Östling, SM0YSR)](https://github.com/robertostling/wspr-tools/blob/master/encode.py)

## Scope and safety

This program only creates an audio file. It does not key a transmitter or
check band plans, station privileges, RF output power, duty cycle, or local
operating rules. Review the WAV file and your station configuration before
using it on air.
