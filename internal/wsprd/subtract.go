// SPDX-License-Identifier: GPL-3.0-or-later
package wsprd

import (
	"errors"
	"fmt"
	"math"

	"github.com/petrvsrex/glenda-wspr/internal/wspr"
)

const (
	wsprdSubtractSymbolSamples = 256
	wsprdSubtractSymbols       = 162
	wsprdSubtractSignalSamples = wsprdSubtractSymbolSamples * wsprdSubtractSymbols
	wsprdSubtractFilterSamples = 360 // upstream requires an even filter length
	wsprdSubtractWorkspace     = 45000
)

// SignalSubtractionStats describes the effect of one coherent subtraction.
// Energies are sums of squared complex sample magnitudes over the portion of
// the decoded signal that overlaps the recording; they are not calibrated
// powers in watts or dBm.
type SignalSubtractionStats struct {
	SamplesModified       int     `json:"samples_modified"`
	EstimatedSignalEnergy float64 `json:"estimated_signal_energy"`
	InputEnergy           float64 `json:"input_energy"`
	ResidualEnergy        float64 `json:"residual_energy"`
	ResidualToInputRatio  float64 `json:"residual_to_input_ratio"`
	MessageType           int     `json:"message_type"`
}

// SubtractDecodedSignal reconstructs a WSPR-2 channel waveform from a
// validated 50-bit payload and subtracts its coherent component from the
// complex 375-Hz baseband recording. baseband is modified in place.
//
// The operation ports the coherent subtract_signal2() path in upstream
// wsprd.c: it creates a continuous-phase reference signal, estimates the
// slowly varying complex channel gain with a 360-sample sine-window low-pass
// filter, and subtracts gain*reference from the received samples.
//
// StartSample is the first sample of the first WSPR symbol relative to the
// beginning of baseband. Negative offsets and signals extending beyond the
// recording are supported using the same zero-padded edge treatment as
// upstream. The payload must unpack as a valid WSPR Type 1, 2, or 3 message.
func SubtractDecodedSignal(baseband []complex64, sync FineSync, payloadWord uint64) (SignalSubtractionStats, error) {
	if len(baseband) == 0 {
		return SignalSubtractionStats{}, errors.New("signal subtraction requires baseband samples")
	}
	if payloadWord >= (uint64(1) << wspr.MessageBits) {
		return SignalSubtractionStats{}, errors.New("WSPR payload exceeds 50 bits")
	}
	message, err := wspr.UnpackWord(payloadWord)
	if err != nil {
		return SignalSubtractionStats{}, fmt.Errorf("cannot subtract invalid WSPR payload: %w", err)
	}
	if !finite(sync.FrequencyOffsetHz) || !finite(sync.DriftHz) {
		return SignalSubtractionStats{}, errors.New("signal subtraction synchronization contains non-finite values")
	}
	if math.Abs(sync.FrequencyOffsetHz) >= float64(WSPR2BasebandSampleRate)/2 {
		return SignalSubtractionStats{}, errors.New("signal subtraction frequency is outside the baseband range")
	}
	if math.Abs(sync.DriftHz) > 20 {
		return SignalSubtractionStats{}, errors.New("signal subtraction drift exceeds 20 Hz")
	}
	first := sync.StartSample
	last := first + wsprdSubtractSignalSamples
	if last <= 1 || first >= len(baseband) {
		return SignalSubtractionStats{}, errors.New("decoded WSPR signal does not overlap the baseband recording")
	}

	// Validate the samples that will be touched before doing any work. The
	// input slice remains unchanged if validation fails.
	for index := maxInt(first, 1); index < minInt(last, len(baseband)); index++ {
		x := baseband[index]
		if !finite(float64(real(x))) || !finite(float64(imag(x))) {
			return SignalSubtractionStats{}, fmt.Errorf("baseband sample %d is not finite", index)
		}
	}

	channelSymbols := wspr.EncodeWord(payloadWord)
	if len(channelSymbols) != wsprdSubtractSymbols {
		return SignalSubtractionStats{}, fmt.Errorf("encoder returned %d channel symbols, want %d", len(channelSymbols), wsprdSubtractSymbols)
	}

	reference := makeWSPRReference(channelSymbols, sync.FrequencyOffsetHz, sync.DriftHz)
	weights, partialSums := makeSubtractionFilter()

	// wsprd allocates 45,000 points for these work arrays. The reference
	// occupies 162*256 samples and is placed 360 samples into the arrays to
	// leave room for the symmetric low-pass filter at its leading edge.
	ci := make([]float32, wsprdSubtractWorkspace)
	cq := make([]float32, wsprdSubtractWorkspace)
	cfi := make([]float32, wsprdSubtractWorkspace)
	cfq := make([]float32, wsprdSubtractWorkspace)

	for sample, ref := range reference {
		index := first + sample
		if index <= 0 || index >= len(baseband) {
			continue
		}
		x := baseband[index]
		ri, rq := real(ref), imag(ref)
		ci[sample+wsprdSubtractFilterSamples] = real(x)*ri + imag(x)*rq
		cq[sample+wsprdSubtractFilterSamples] = imag(x)*ri - real(x)*rq
	}

	halfFilter := wsprdSubtractFilterSamples / 2
	for i := halfFilter; i < wsprdSubtractWorkspace-halfFilter; i++ {
		var sumI, sumQ float32
		for j, weight := range weights {
			sumI += weight * ci[i-halfFilter+j]
			sumQ += weight * cq[i-halfFilter+j]
		}
		cfi[i], cfq[i] = sumI, sumQ
	}

	stats := SignalSubtractionStats{MessageType: message.Type}
	for sample, ref := range reference {
		index := first + sample
		if index <= 0 || index >= len(baseband) {
			continue
		}

		norm := float32(1)
		if sample < halfFilter {
			norm = partialSums[halfFilter+sample]
		} else if sample > wsprdSubtractSignalSamples-1-halfFilter {
			norm = partialSums[halfFilter+wsprdSubtractSignalSamples-1-sample]
		}
		if norm <= 0 || !finite(float64(norm)) {
			return SignalSubtractionStats{}, errors.New("invalid low-pass edge normalization")
		}

		filteredIndex := sample + wsprdSubtractFilterSamples
		ri, rq := real(ref), imag(ref)
		componentI := (cfi[filteredIndex]*ri - cfq[filteredIndex]*rq) / norm
		componentQ := (cfi[filteredIndex]*rq + cfq[filteredIndex]*ri) / norm
		if !finite(float64(componentI)) || !finite(float64(componentQ)) {
			return SignalSubtractionStats{}, errors.New("non-finite reconstructed WSPR signal component")
		}
		x := baseband[index]
		beforeI, beforeQ := float64(real(x)), float64(imag(x))
		afterI := beforeI - float64(componentI)
		afterQ := beforeQ - float64(componentQ)
		stats.SamplesModified++
		stats.EstimatedSignalEnergy += float64(componentI)*float64(componentI) + float64(componentQ)*float64(componentQ)
		stats.InputEnergy += beforeI*beforeI + beforeQ*beforeQ
		stats.ResidualEnergy += afterI*afterI + afterQ*afterQ
	}
	if stats.SamplesModified == 0 {
		return SignalSubtractionStats{}, errors.New("decoded WSPR signal has no samples inside the recording")
	}
	if stats.InputEnergy > 0 {
		stats.ResidualToInputRatio = stats.ResidualEnergy / stats.InputEnergy
	}

	// All possible validation and model construction have completed. Apply
	// the reconstructed component only now, so errors above never partially
	// modify the caller's recording.
	for sample, ref := range reference {
		index := first + sample
		if index <= 0 || index >= len(baseband) {
			continue
		}
		norm := float32(1)
		if sample < halfFilter {
			norm = partialSums[halfFilter+sample]
		} else if sample > wsprdSubtractSignalSamples-1-halfFilter {
			norm = partialSums[halfFilter+wsprdSubtractSignalSamples-1-sample]
		}
		filteredIndex := sample + wsprdSubtractFilterSamples
		ri, rq := real(ref), imag(ref)
		componentI := (cfi[filteredIndex]*ri - cfq[filteredIndex]*rq) / norm
		componentQ := (cfi[filteredIndex]*rq + cfq[filteredIndex]*ri) / norm
		baseband[index] -= complex(componentI, componentQ)
	}

	return stats, nil
}

func makeWSPRReference(channelSymbols []byte, frequency, drift float64) []complex64 {
	reference := make([]complex64, wsprdSubtractSignalSamples)

	// These locals are float in wsprd.c. In particular, twopidt is rounded
	// to float before it is multiplied by the per-symbol frequency term.
	pi := float32(4 * math.Atan(1.0))
	dt := float32(1.0 / float64(WSPR2BasebandSampleRate))
	df := float32(float64(WSPR2BasebandSampleRate) / float64(wsprdSubtractSymbolSamples))
	twopidt := float32(2.0 * float64(pi) * float64(dt))
	f0 := float32(frequency)
	drift0 := float32(drift)
	nsym := float32(wsprdSubtractSymbols)

	var phase float32
	for symbol, channelSymbol := range channelSymbols {
		symbolFloat := float32(symbol)
		channelFloat := float32(channelSymbol)

		// wsprd.c uses double literals in this expression, so the float
		// operands are promoted to double and dphi is rounded on assignment.
		halfSymbols := float64(nsym) / 2.0
		driftTerm := (float64(drift0) / 2.0) *
			(float64(symbolFloat)-halfSymbols) / halfSymbols
		toneTerm := (float64(channelFloat) - 1.5) * float64(df)
		delta := float32(float64(twopidt) *
			(float64(f0) + driftTerm + toneTerm))

		for sample := 0; sample < wsprdSubtractSymbolSamples; sample++ {
			index := symbol*wsprdSubtractSymbolSamples + sample
			reference[index] = complex(float32(math.Cos(float64(phase))), float32(math.Sin(float64(phase))))
			phase += delta
		}
	}
	return reference
}

func makeSubtractionFilter() ([]float32, []float32) {
	weights := make([]float32, wsprdSubtractFilterSamples)
	partialSums := make([]float32, wsprdSubtractFilterSamples)

	// pi and the angle expression are float in wsprd.c; sin() receives the
	// angle promoted to double and its result is assigned back to float.
	pi := float32(4 * math.Atan(1.0))
	denominator := float32(wsprdSubtractFilterSamples - 1)
	var norm float32
	for i := range weights {
		angle := float32(pi * float32(i) / denominator)
		weights[i] = float32(math.Sin(float64(angle)))
		norm += weights[i]
	}
	for i := range weights {
		weights[i] /= norm
	}
	for i := 1; i < len(weights); i++ {
		partialSums[i] = partialSums[i-1] + weights[i]
	}
	return weights, partialSums
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
