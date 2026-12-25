# WSPR reference decodes

This directory contains reference decode logs for the WSPR WAV recordings from the Zenodo dataset listed below. The logs are plain-text output produced by the `wsprd` decoder shipped with WSJT-X.

## Source recording dataset

- **Title:** WSPR full data recording from N6OL
- **Author:** Nicklas Johnson (N6OL)
- **Zenodo record:** <https://zenodo.org/records/846471>
- **DOI:** <https://doi.org/10.5281/zenodo.846471>
- **License:** Creative Commons Attribution 4.0 International (CC BY 4.0)
- **Recording context:** Solar Eclipse QSO Party (SEQP), 21 August 2017
- **Recording location:** Falls City, Nebraska, USA; locator EN20eb
- **Recording equipment:** Elecraft KX3 and Buddistick vertical antenna
- **Recording format:** the WAV files used for this benchmark are 16-bit, mono PCM at 12,000 samples/second.

The Zenodo record notes that some early beacons transmitted by N6OL used the incorrect locator `EM17hp`; this was corrected at 17:54 UTC. N6OL's correct location for those transmissions is `EN20eb`. Keep this provenance note in mind when interpreting the original recording and its decoded messages.

## Reference log generation

The reference logs in this directory were generated locally from the corresponding WAV files using the `wsprd` executable included with WSJT-X on macOS.

All 66 recordings were decoded with the same dial frequency:

- **Dial frequency:** `14.0956 MHz`
- **Decoder option:** `-wf`
- **Input files:** `testwavs/*.wav` (kept outside this repository)
- **Output files:** `testdata/reference/<recording-basename>.txt`

Example command:

```sh
/Applications/wsjtx.app/Contents/MacOS/wsprd \
  -wf 14.0956 \
  testwavs/170821_1642.wav \
  > testdata/reference/170821_1642.txt 2>&1
```

To regenerate all logs on macOS:

```sh
WSPRD="${WSPRD:-/Applications/wsjtx.app/Contents/MacOS/wsprd}"
DIAL_FREQUENCY="${DIAL_FREQUENCY:-14.0956}"

mkdir -p testdata/reference

for wav in testwavs/*.wav; do
    [ -f "$wav" ] || continue
    name=$(basename "$wav" .wav)
    "$WSPRD" -wf "$DIAL_FREQUENCY" "$wav" \
        > "testdata/reference/${name}.txt" 2>&1
done
```

The exact WSJT-X/`wsprd` version used to generate a reference set should be recorded when the logs are regenerated. Different decoder versions or options may produce slightly different results, especially for signals near the decoding threshold.

## Log format

A normal decoded-message line from `wsprd` contains these fields:

1. UTC time (HHMM, as shown by `wsprd`)
2. SNR in dB
3. Time offset (`DT`) in seconds
4. Received RF frequency in MHz
5. Frequency drift reported by the decoder
6. Callsign or callsign-hash display
7. Maidenhead locator (when available)
8. Reported transmitter power in dBm

The files may also contain a `<DecodeFinished>` marker. It is not a decoded message.

## How the files are used

These logs are a **reference benchmark** for comparing Glenda-WSPR's future decoder against an independent implementation. They are not decoder input; the corresponding WAV recordings are the audio input.

When comparing Glenda-WSPR output with these logs:

- Compare decoded message content first (callsign/hash, locator and power).
- Treat SNR, `DT`, frequency and drift as estimates from a particular decoder implementation; exact numerical equality is not expected.
- A Type 3 callsign may be shown as a hash or placeholder if the decoder has no callsign-hash mapping for it.
- A missed decode is not automatically proof of a protocol error. Record signal level, frequency, timing and decoder settings when investigating differences.

## Attribution

The source recordings are by Nicklas Johnson (N6OL), published on Zenodo under CC BY 4.0. If these reference logs or derived benchmark material are redistributed, retain attribution to the original dataset and link to the Zenodo record and license.
