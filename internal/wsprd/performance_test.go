package wsprd

import (
	"bytes"
	"math"
	"os"
	"testing"

	"github.com/petrvsrex/glenda-wspr/internal/wav"
)

var (
	benchmarkFFTOutput         []complex64
	benchmarkSpectrogramOutput PowerSpectrogram
	benchmarkBasebandOutput    []complex64
	benchmarkDecodeOutput      DecoderResult
)

func BenchmarkMixedFFT512(b *testing.B) {
	plan, err := newMixedFFTPlan(wsprdSpectrumFFTSize)
	if err != nil {
		b.Fatal(err)
	}

	input := make([]complex64, wsprdSpectrumFFTSize)
	output := make([]complex64, wsprdSpectrumFFTSize)
	work := make([]complex64, wsprdSpectrumFFTSize)

	for i := range input {
		input[i] = complex(
			float32(math.Sin(float64(i)*0.013)),
			float32(math.Cos(float64(i)*0.017)),
		)
	}

	b.ReportAllocs()
	b.SetBytes(int64(len(input) * 8))
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		plan.transformInto(output, work, input, 0, 1, false)
	}

	benchmarkFFTOutput = output
}

func BenchmarkComputePowerSpectrogram(b *testing.B) {
	baseband := make([]complex64, WSPR2BasebandSamples)

	for i := range baseband {
		baseband[i] = complex(
			float32(math.Sin(float64(i)*0.013)),
			float32(math.Cos(float64(i)*0.017)),
		)
	}

	b.ReportAllocs()
	b.SetBytes(int64(len(baseband) * 8))
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		result, err := ComputePowerSpectrogram(baseband)
		if err != nil {
			b.Fatal(err)
		}
		benchmarkSpectrogramOutput = result
	}
}

func BenchmarkDownconvertWSPR2(b *testing.B) {
	samples := make([]int16, WSPR2AudioSampleRate*114)

	for i := range samples {
		value := 12000 * math.Sin(
			2*math.Pi*1500*float64(i)/WSPR2AudioSampleRate,
		)
		samples[i] = int16(value)
	}

	b.ReportAllocs()
	b.SetBytes(int64(len(samples) * 2))
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		result, err := DownconvertWSPR2(samples, WSPR2AudioSampleRate)
		if err != nil {
			b.Fatal(err)
		}
		benchmarkBasebandOutput = result
	}
}

func BenchmarkDecodeWSPR2(b *testing.B) {
	filename := os.Getenv("WSPR_BENCH_WAV")
	if filename == "" {
		b.Skip("set WSPR_BENCH_WAV to an absolute WAV path")
	}

	data, err := os.ReadFile(filename)
	if err != nil {
		b.Fatal(err)
	}

	sampleRate, samples, err := wav.ReadPCM16(bytes.NewReader(data))
	if err != nil {
		b.Fatal(err)
	}

	options := DefaultDecoderOptions()
	options.Candidates = WidebandCandidateOptions()

	b.ReportAllocs()
	b.SetBytes(int64(len(samples) * 2))
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		result, err := DecodeWSPR2PCM16(samples, int(sampleRate), options)
		if err != nil {
			b.Fatal(err)
		}
		benchmarkDecodeOutput = result
	}
}
