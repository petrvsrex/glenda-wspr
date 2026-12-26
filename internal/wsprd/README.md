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
fine timing within +/-32 samples at 16-sample intervals and fine frequency
within +/-2 Hz at 0.05-Hz intervals. The reported timing offset remains relative
to the nominal two-second WSPR start.

`NoncoherentSequenceDetection` ports the block-based detector used by wsprd.
For each 162-symbol transmission it computes four complex tone correlations
per symbol, evaluates all possible data-bit sequences in each block, and
produces max-log soft metrics. Supported block lengths are 1, 2, 3, 6 and 9
symbols. A positive signed metric favours encoded bit 1; `FanoLLR` converts the
sign convention expected by Glenda's Fano decoder. The unsigned `Values`
field mirrors wsprd's 0..255 symbol representation centred on 128.

The fine search and demodulator are deliberately exposed as separate
operations. This lets the caller compare block lengths, apply sync/RMS quality
thresholds, and choose the FEC decoder without mixing those policies into the
signal-processing routines.

The implementation is based on the `sync_and_demodulate()` and
`noncoherent_sequence_detection()` routines in the current official source:
https://github.com/WSJTX/wsjtx/blob/master/lib/wsprd/wsprd.c.
