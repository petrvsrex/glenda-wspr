# WSPR receive front end

This package starts a native-Go port of the WSPR-2 receive path in WSJT-X's
`lib/wsprd` directory. It intentionally lives separately from Glenda's earlier
experimental decoder so both implementations can be compared during the port.

The first stage implements the same operations as `wsprd.c`:

1. `readwavfile()`: channelize 12 kHz real audio around 1500 Hz by taking the
   corresponding FFT bins, then inverse-transform them to 375 Hz complex
   baseband.
2. The main-loop 512-point FFT: apply the same sine window, advance by 128
   samples, shift the spectrum, and accumulate power.
3. Spectrum preparation: smooth with a seven-bin boxcar, estimate the noise
   floor from the 30th percentile, and normalize relative power.

The upstream implementation uses FFTW's real-to-complex transform followed by
an inverse complex transform. This port uses a standard-library mixed-radix
complex FFT on real-valued input; it consumes the same positive-frequency bins
and produces the same channel representation, although floating-point results
are not promised to be bit-identical to FFTW.

The transform implementation uses only Go's standard library and mixed radices
2, 3 and 5. The production WSPR-2 transform lengths (1,474,560 and 46,080) are
both supported. No CGO, FFTW, Fortran, or platform-specific code is required.

## Upstream reference and attribution

The algorithm is based on `wsprd.c` in WSJT-X `lib/wsprd`. The original
baseband and spectrum port was started against the WSJT-X 2.7.0 source line;
the refinement sequence and calibration constants in this stage were checked
against the current official `WSJTX/wsjtx` master source.

- Joe Taylor, K1JT, copyright 2001-2018.
- Steven Franke, K9AN, copyright 2014-2018.
- Upstream source: https://github.com/WSJTX/wsjtx/tree/master/lib/wsprd

The upstream file identifies its license as GNU GPL version 3, with the option
to use a later version. This port is distributed under GPL-3.0-or-later.

## Stage 2: candidate acquisition

`FindCandidates` implements the first candidate-selection pass from `wsprd.c`:

1. Scan normalized spectral bins 1 through 409 for strict local maxima.
2. Retain at most 200 acquired entries, matching the upstream candidate-array
   capacity. With `MoreCandidates`, append every third bin whose normalized
   power exceeds the upstream -8 dB in-band threshold, until that capacity is
   reached. This deliberately does not remove duplicate bins; upstream removes
   duplicate signal estimates after timing/frequency synchronization.
3. Filter candidates by frequency offset from the 1500 Hz channel centre.
4. Calculate reported WSPR-2 SNR as `10*log10(relative_power) - 26.3` dB,
   sort from highest to lowest SNR, and apply the caller's output limit.

`DefaultCandidateOptions` uses the ordinary wsprd +/-110 Hz range;
`WidebandCandidateOptions` uses the +/-150 Hz range corresponding to `wsprd -w`.
The candidate output limit may be set from 1 to 200. It is an output cap after
frequency filtering and SNR sorting; the internal acquisition pool remains
limited to 200 as in the upstream implementation.

The spectrum path now retains upstream float32 rounding points for per-frame
power, the seven-bin sum, the sorted noise estimate, normalized peak values,
strict local-maximum comparisons, candidate frequency, and stored SNR. The
public diagnostic structs keep float64 fields, but expose exact float64
representations of the upstream float32 results. This narrows the numerical
gap with `wsprd.c` before synchronization; the mixed-radix FFT itself is
still not promised to be bit-identical to FFTW.

This stage only finds and ranks spectral peaks. A peak is not yet a WSPR
message. Timing, frequency and drift synchronization are the next stage.


## Stage 3: coarse synchronization

`ComputePowerSpectrogram` retains the 512-bin power spectrum for every FFT
frame rather than only the average spectrum. This is the time/frequency matrix
(`ps[512][nffts]`) used by the upstream coarse synchronization search. The
average-spectrum path now sums this same matrix, so candidate acquisition and
synchronization consume one consistent set of FFT frames. The 512-point sine
window uses the upstream coefficient `sin(0.006147931*j)`.

`FindCoarseSync` evaluates each candidate over the upstream coarse grid:

- five adjacent centre-frequency bins (`if0-2` through `if0+2`);
- 32 half-symbol frame offsets (`k0=-10` through `k0=21`);
- integer linear drift from `-MaxDriftHz` through `+MaxDriftHz`, defaulting to
  4 Hz;
- the 162-bit protocol sync vector and the four tone-bin groups at offsets
  `-3`, `-1`, `+1`, and `+3`.

The returned `CoarseSync` reports the best coarse frequency offset, start
sample offset, time offset relative to wsprd's nominal two-second start, drift,
sync metric, and number of usable symbols. Results stay in candidate order;
no deduplication, fine synchronization, threshold rejection, or demodulation is
performed yet. Samples falling outside the available spectrogram are skipped
safely, allowing partial synchronization near recording boundaries.

The WSPR-2 candidate SNR correction is 26.3 dB, matching the current upstream `snr_scaling_factor` for `wspr_type == 2`.


## Stage 4: fine synchronization and soft demodulation

`FindFineSync` ports the refinement sequence performed by
`sync_and_demodulate()` in the current upstream `wsprd.c`: coarse timing within
+/-128 baseband samples at 64-sample intervals; coarse frequency within +/-2 Hz
at 0.25-Hz intervals; drift trials at +/-0.5 Hz; then, when sync exceeds 0.10,
fine timing within +/-32 samples at 8-sample intervals and fine frequency
within +/-2 Hz at 0.05-Hz intervals. The Go port deliberately uses a denser
fine-time step than upstream's 16-sample grid. The reported timing offset
remains relative to the nominal two-second WSPR start.

`NoncoherentSequenceDetection` ports the block-based detector used by wsprd.
For each 162-symbol transmission it computes four complex tone correlations
per symbol, evaluates all possible data-bit sequences in each block, and
produces max-log soft metrics. Supported block lengths are 1, 2, 3, 6 and 9
symbols. A positive signed metric favours encoded bit 1; `FanoLLR` converts the
sign convention expected by Glenda's Fano decoder. The unsigned `Values`
field mirrors wsprd's 0..255 symbol representation centred on 128.

The oscillator recurrence, correlator accumulators, block combinations,
soft-metric normalization and byte quantization use float32 intermediates to
match the arithmetic types and rounding points in upstream `wsprd.c`.
Double-precision expressions are retained only where the C source's double
literals promote an expression before assigning it back to a float. Tests in
`float32_parity_test.go` compare synchronization and soft-symbol results with
a separate C-style float32 reference calculation.

The fine search and demodulator are deliberately exposed as separate
operations. This lets the caller compare block lengths and retain the sync/RMS
measurements independently of FEC decoding. `FanoLLR` remains available for
comparison with the earlier experimental decoder; the wsprd port consumes the
unsigned `Values` bytes directly.

The implementation is based on the `sync_and_demodulate()` and
`noncoherent_sequence_detection()` routines in the current official source:
https://github.com/WSJTX/wsjtx/blob/master/lib/wsprd/wsprd.c.

## Stage 5: WSPR Fano decoding and payload validation

`DecodeDemodulated` and `DecodeSoftSymbols` port the soft-decision Fano
sequential decoder from upstream `fano.c`. The port retains the Layland-
Lushbaugh rate-1/2, K=32 convolutional code (`0xf2d05351` and
`0xe4613c47`), the 31-bit zero tail, the four branch metrics per trellis
step, the best/second-best branch ordering, threshold tightening and
backtracking rules, and the upstream cycle budget.

The Fano branch metrics use `metric_tables[2]` from upstream
`metric_tables.c` (the simulated 2-FSK, Es/No=6 dB table). As in `wsprd.c`,
the two 256-entry integer tables are calculated with a default bias of 0.45:
`round(10*(table[i]-bias))` and
`round(10*(table[255-i]-bias))`. The default threshold step is 60 and the
maximum work budget is 10,000 cycles per trellis input bit (81 input bits).

`DecodeDemodulated` first applies wsprd's default soft-symbol RMS gate
(`52*(50/64) = 40.625` for the default symbol normalization factor of 50).
It then deinterleaves the 162 unsigned soft bytes, runs Fano over 81 input
bits, extracts the 50-bit payload, and calls `wspr.UnpackWord` to validate and
unpack Type 1, Type 2, or Type 3 messages. `DecodeSoftSymbols` performs the
same deinterleaving, FEC and payload validation without applying the RMS gate.

`FanoResult` exposes the decoded payload, unpacked message, final path metric,
cycle count, maximum trellis progress, decoded bytes, and input RMS. Timeout
and invalid-payload errors are reported separately, while retaining available
decoder diagnostics in the returned result.

The Fano algorithm originates with Phil Karn, KA9Q (1994), with minor
modifications by Joe Taylor, K1JT, in WSJT-X. This Go implementation is based
on the current official `lib/wsprd/fano.c`; the calibration table is based on
`lib/wsprd/metric_tables.c`. Both are distributed under GPL-3.0-or-later.

## Stage 6: coherent signal subtraction

`SubtractDecodedSignal` ports the coherent `subtract_signal2()` routine from
current upstream `wsprd.c`. It accepts a validated 50-bit payload and the fine
frequency, drift, and start-sample estimate. The payload is re-encoded through
the shared WSPR encoder to recover the exact 162 channel-tone symbols.

The reference phase increment and low-pass window also preserve the
float storage points in `subtract_signal2()`: `dt`, `df`, `pi`, and
`twopidt` are stored as float before the promoted double expressions are
assigned back to float; phase recurrence, filter weights, normalization, and
partial sums remain float. Dedicated tests compare these paths with separate
C-style reference calculations.

The subtractor then:

1. Builds the continuous-phase complex reference waveform at 375 samples/s,
   including the per-symbol frequency-drift model.
2. Multiplies the received baseband by the conjugate reference to estimate the
   complex channel gain.
3. Low-pass filters that gain with the upstream 360-sample normalized sine
   window, including the leading/trailing edge normalization.
4. Reconstructs and subtracts the coherent component in place.

Negative start offsets and transmissions truncated by either recording edge
are supported. The input is validated before any samples are modified. The
returned energy figures are uncalibrated sums of squared complex sample
magnitudes over the overlapping portion of the transmission.

This stage implements one subtraction operation only. Candidate re-search,
multiple decode passes, duplicate handling, and pass-level stopping conditions
belong to the subsequent decoder orchestration stage.

The implementation is based on `subtract_signal2()` in the current official
WSJT-X source:
https://github.com/WSJTX/wsjtx/blob/master/lib/wsprd/wsprd.c.

## Stage 7: iterative decoder orchestration

`DecodeWSPR2` now connects the Stage 1-6 components into a complete native-Go
WSPR-2 receive loop. It copies the supplied complex 375-Hz baseband, so the
caller's input is never modified. `DecodeWSPR2PCM16` additionally performs the
12-kHz PCM channelization; `DecodeWSPR2WAV` accepts a byte slice containing a
mono, 16-bit PCM RIFF/WAVE recording.

Each pass recalculates the spectrogram and averaged spectrum from the current
residual, normalizes it, acquires up to the upstream 200 spectral candidates,
and evaluates coarse synchronization. The acquired candidates retain the
upstream SNR-descending order, and all acquired candidates receive fine
synchronization by default. An optional lower Glenda fine-sync cap selects the
strongest coarse-sync hypotheses before refinement; this can reduce sensitivity
and is intended only for resource-constrained runs. The fine-grid refinement
gate defaults to 0.10; the post-refinement candidate threshold is 0.12 on
passes 1 and 2, and 0.10 on the deep third pass.

The first two passes use one-symbol noncoherent detection. The third pass
disables coarse and local drift refinement and tries block sizes 1, 2 and 3,
followed by a one-symbol retry with bit-by-bit normalization. Each block
configuration uses wsprd's timing-jitter sequence: 0, -8, +8, -16, +16,
through -64 and +64 baseband samples. The first successful Fano decode ends
the block/jitter search, even if the subsequent WSPR payload sanity check
rejects the decoded bits.

The pass counter therefore distinguishes Fano completions from valid unpacked
WSPR payloads. A Fano completion, not the number of printed/unique messages,
controls whether the second pass is skipped. Valid payloads are reconstructed
and subtracted using the unjittered refined timing estimate; jitter is used
only while producing soft symbols. A valid signal is subtracted before output
duplicate suppression.

The default is three passes and 50 output messages. A single-pass
configuration disables subtraction. `-wsprd-quick` at the CLI retains only
the zero-jitter trial; it is intended for diagnostics and is not the
representative benchmark mode. The representative 66-recording benchmark
uses all 200 fine-sync candidates, the wideband +/-150 Hz range, and full
timing-jitter recovery.

`DecoderResult` includes accepted messages, per-pass counters, and candidate
attempt diagnostics, including each block/jitter trial. Independent WSJT-X
reference comparison remains the benchmark's job. The default fine-sync limit
is the full 200-candidate acquisition pool; a lower value is an explicit
Glenda resource limit and is not present in upstream wsprd. Use
`DefaultDecoderOptions` before overriding individual values.

This orchestration now follows the upstream three-pass, jitter, block-plan
and refined-candidate ordering structure. Candidate acquisition and reporting
still have Glenda-specific elements. In particular, the Type 3 callsign-hash
table/unpack validation and the optional OSD path are not yet a complete Go
port of the upstream path. A successful benchmark therefore improves confidence
but does not by itself prove full behavioral parity with WSJT-X.
