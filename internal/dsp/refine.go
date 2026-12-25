package dsp

import (
	"errors"
	"math"
)

// RefineSearchCandidate searches a small timing/frequency neighbourhood around
// a coarse candidate. It uses only a sparse subset of known WSPR sync symbols
// so refinement remains affordable on low-power systems.
func RefineSearchCandidate(samples []int16, sampleRate, samplesPerSymbol int, syncBits [162]byte, candidate SearchCandidate, timeRadiusMS, timeStepMS int, frequencyRadiusHz, frequencyStepHz float64, pilotCount int) (SearchCandidate, error) {
	if sampleRate <= 0 || samplesPerSymbol <= 0 {
		return SearchCandidate{}, errors.New("sample rate and samples per symbol must be positive")
	}
	if timeRadiusMS < 0 || timeStepMS <= 0 || timeRadiusMS > 5000 {
		return SearchCandidate{}, errors.New("invalid refinement timing range (radius must be 0..5000 ms and step positive)")
	}
	if math.IsNaN(frequencyRadiusHz) || math.IsInf(frequencyRadiusHz, 0) ||
		math.IsNaN(frequencyStepHz) || math.IsInf(frequencyStepHz, 0) ||
		frequencyRadiusHz < 0 || frequencyStepHz <= 0 {
		return SearchCandidate{}, errors.New("invalid refinement frequency range")
	}
	if pilotCount < 8 || pilotCount > 162 {
		return SearchCandidate{}, errors.New("refinement pilot count must be between 8 and 162")
	}
	if math.IsNaN(candidate.CenterHz) || math.IsInf(candidate.CenterHz, 0) || candidate.CenterHz <= 0 {
		return SearchCandidate{}, errors.New("candidate centre frequency must be positive and finite")
	}
	timePointCount := (2*timeRadiusMS)/timeStepMS + 2
	frequencyPointCount := int(math.Ceil((2*frequencyRadiusHz)/frequencyStepHz)) + 2
	if timePointCount > 101 || frequencyPointCount > 101 || timePointCount*frequencyPointCount > 2500 {
		return SearchCandidate{}, errors.New("refinement grid is too large; reduce radius or increase step")
	}

	if candidate.CoarseCenterHz <= 0 {
		candidate.CoarseCenterHz = candidate.CenterHz
	}
	if candidate.CoarseStartSample == 0 && candidate.StartSample != 0 {
		candidate.CoarseStartSample = candidate.StartSample
	}

	messageSamples := 162 * samplesPerSymbol
	maxStart := len(samples) - messageSamples
	if candidate.StartSample < 0 || candidate.StartSample > maxStart {
		return SearchCandidate{}, errors.New("candidate does not contain a complete WSPR window")
	}

	pilotIndices := make([]int, pilotCount)
	for i := range pilotIndices {
		pilotIndices[i] = i * 161 / (pilotCount - 1)
	}

	timeRadius := int(math.Round(float64(sampleRate) * float64(timeRadiusMS) / 1000))
	timeStep := int(math.Round(float64(sampleRate) * float64(timeStepMS) / 1000))
	if timeStep < 1 {
		timeStep = 1
	}
	starts := steppedInts(candidate.StartSample-timeRadius, candidate.StartSample+timeRadius, timeStep)
	frequencies := steppedFloats(candidate.CenterHz-frequencyRadiusHz, candidate.CenterHz+frequencyRadiusHz, frequencyStepHz)

	best := candidate
	bestScore := -1.0
	for _, start := range starts {
		if start < 0 || start > maxStart {
			continue
		}
		for _, centerHz := range frequencies {
			spacing := float64(sampleRate) / float64(samplesPerSymbol)
			if centerHz-1.5*spacing <= 0 || centerHz+1.5*spacing >= float64(sampleRate)/2 {
				continue
			}
			score := pilotSyncEnergyScore(samples, start, sampleRate, samplesPerSymbol, centerHz, syncBits, pilotIndices)
			if score > bestScore {
				bestScore = score
				best.StartSample = start
				best.StartSeconds = float64(start) / float64(sampleRate)
				best.CenterHz = centerHz
			}
		}
	}
	if bestScore < 0 {
		return SearchCandidate{}, errors.New("no usable timing/frequency points in refinement window")
	}
	best.Refined = true
	best.RefinementScore = bestScore
	best.FrequencyShiftHz = best.CenterHz - candidate.CoarseCenterHz
	return best, nil
}

func pilotSyncEnergyScore(samples []int16, start, sampleRate, samplesPerSymbol int, centerHz float64, syncBits [162]byte, pilotIndices []int) float64 {
	spacing := float64(sampleRate) / float64(samplesPerSymbol)
	var good, total float64
	for _, symbolIndex := range pilotIndices {
		segmentStart := start + symbolIndex*samplesPerSymbol
		segment := samples[segmentStart : segmentStart+samplesPerSymbol]
		var powers [4]float64
		for tone := 0; tone < 4; tone++ {
			frequency := centerHz + (float64(tone)-1.5)*spacing
			powers[tone] = goertzelPower(segment, sampleRate, frequency)
			total += powers[tone]
		}
		if syncBits[symbolIndex]&1 == 0 {
			good += powers[0] + powers[2]
		} else {
			good += powers[1] + powers[3]
		}
	}
	if total <= 0 {
		return 0
	}
	return good / total
}

func fullSyncEnergyScore(samples []int16, sampleRate, samplesPerSymbol int, centerHz float64, syncBits [162]byte) float64 {
	pilotIndices := make([]int, 162)
	for i := range pilotIndices {
		pilotIndices[i] = i
	}
	return pilotSyncEnergyScore(samples, 0, sampleRate, samplesPerSymbol, centerHz, syncBits, pilotIndices)
}

// goertzelPower returns the squared magnitude at one exact frequency. It is
// deliberately implemented without external DSP packages or CGO.
func goertzelPower(samples []int16, sampleRate int, frequency float64) float64 {
	coefficient := 2 * math.Cos(2*math.Pi*frequency/float64(sampleRate))
	var previous, previous2 float64
	for _, sample := range samples {
		current := float64(sample) + coefficient*previous - previous2
		previous2 = previous
		previous = current
	}
	power := previous*previous + previous2*previous2 - coefficient*previous*previous2
	if power < 0 {
		return 0
	}
	return power
}

func steppedInts(minimum, maximum, step int) []int {
	if step < 1 {
		step = 1
	}
	values := make([]int, 0, (maximum-minimum)/step+2)
	for value := minimum; value <= maximum; value += step {
		values = append(values, value)
	}
	if len(values) == 0 || values[len(values)-1] != maximum {
		values = append(values, maximum)
	}
	return values
}

func steppedFloats(minimum, maximum, step float64) []float64 {
	count := int(math.Floor((maximum-minimum)/step + 1e-9))
	values := make([]float64, 0, count+2)
	for i := 0; i <= count; i++ {
		values = append(values, minimum+float64(i)*step)
	}
	if len(values) == 0 || math.Abs(values[len(values)-1]-maximum) > 1e-9 {
		values = append(values, maximum)
	}
	return values
}
