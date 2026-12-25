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

The algorithm is based on the `readwavfile()` and spectrum-processing portions
of `wsprd.c` in WSJT-X `lib/wsprd`. The upstream tree revision inspected for
this port was `b4f9a4` (the tree identifies the WSJT-X 2.7.0 source line).

- Joe Taylor, K1JT, copyright 2001-2018.
- Steven Franke, K9AN, copyright 2014-2018.
- Upstream source: https://sourceforge.net/p/wsjt/wsjtx/ci/master/tree/lib/wsprd/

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
