package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"strings"

	"github.com/petrvsrex/glenda-wspr/internal/dsp"
	"github.com/petrvsrex/glenda-wspr/internal/wav"
	"github.com/petrvsrex/glenda-wspr/internal/wspr"
)

const (
	version             = "0.1.0-dev"
	sampleRate          = 12000
	samplesPerSymbol    = 8192
	toneSpacingHz       = float64(sampleRate) / float64(samplesPerSymbol)
	defaultCenterToneHz = 1500.0
	defaultAmplitude    = 0.75
	secondsPerMessage   = float64(wspr.SymbolCount*samplesPerSymbol) / sampleRate
)

func main() {
	if len(os.Args) < 2 {
		usage(os.Stderr)
		os.Exit(2)
	}

	var err error
	switch os.Args[1] {
	case "encode":
		err = runEncode(os.Args[2:])
	case "decode":
		err = runDecode(os.Args[2:])
	case "version", "-version", "--version":
		fmt.Println("glenda-wspr", version)
		return
	case "help", "-h", "--help":
		usage(os.Stdout)
		return
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", os.Args[1])
		usage(os.Stderr)
		os.Exit(2)
	}

	if err != nil {
		fmt.Fprintln(os.Stderr, "glenda-wspr:", err)
		os.Exit(1)
	}
}

func usage(w io.Writer) {
	fmt.Fprintf(w, `glenda-wspr %s

Usage:
  glenda-wspr encode -call CALL -power DBM [-type auto|1|2|3] [-grid GRID] [-output FILE]
  glenda-wspr decode -input FILE [-tone HZ] [-offset SECONDS]
  glenda-wspr version

Commands:
  encode    Encode a WSPR Type 1, Type 2 or Type 3 message to a mono PCM WAV file
  decode    Demodulate a symbol-aligned WSPR WAV file (initial decoder stage)
  version   Print version information

Use "glenda-wspr encode -help" or "glenda-wspr decode -help" for command options.
`, version)
}

// runDecode performs the initial receive-chain stage: it reads a supported WAV
// file, extracts one aligned WSPR transmission and makes hard decisions for
// the four FSK tones. Payload/FEC decoding and automatic signal acquisition
// are intentionally not part of this first decoder milestone.
func runDecode(args []string) error {
	fs := flag.NewFlagSet("decode", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	input := fs.String("input", "", "input WAV file (mono PCM16, 12000 Hz)")
	tone := fs.Float64("tone", defaultCenterToneHz, "centre audio frequency in Hz (default 1500)")
	offset := fs.Float64("offset", 0, "seconds from start of WAV to first WSPR symbol (default 0)")
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(), `Usage:
  glenda-wspr decode -input FILE [-tone HZ] [-offset SECONDS]

Options:
`)
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("unexpected positional arguments; see -help")
	}
	if strings.TrimSpace(*input) == "" {
		return errors.New("-input is required; see -help")
	}
	result, err := decodeWAV(*input, *tone, *offset)
	if err != nil {
		return err
	}

	fmt.Printf("WAV:                 %s\n", *input)
	fmt.Printf("Sample rate:         %d Hz\n", result.SampleRate)
	fmt.Printf("First symbol sample: %d (offset %.3f seconds)\n", result.StartSample, *offset)
	fmt.Printf("Centre frequency:    %.3f Hz\n", *tone)
	fmt.Printf("Demodulated symbols: %d\n", len(result.Symbols))
	fmt.Printf("Sync-bit matches:    %d/%d\n", result.SyncMatches, wspr.SymbolCount)
	fmt.Printf("Mean tone confidence: %.4f\n", result.MeanConfidence)
	fmt.Printf("Channel symbols:     %s\n", formatSymbols(result.Symbols))
	fmt.Println("Message decoding:    not implemented yet (FEC/payload decoding is the next stage)")
	fmt.Println("Note: input must be symbol-aligned; automatic timing/frequency search is not implemented yet.")
	return nil
}

type decodeResult struct {
	SampleRate     uint32
	StartSample    int
	Symbols        []byte
	SyncMatches    int
	MeanConfidence float64
}

func decodeWAV(filename string, centerHz, offsetSeconds float64) (decodeResult, error) {
	if math.IsNaN(centerHz) || math.IsInf(centerHz, 0) {
		return decodeResult{}, errors.New("-tone must be a finite frequency")
	}
	if math.IsNaN(offsetSeconds) || math.IsInf(offsetSeconds, 0) || offsetSeconds < 0 {
		return decodeResult{}, errors.New("-offset must be a finite, non-negative number of seconds")
	}
	file, err := os.Open(filename)
	if err != nil {
		return decodeResult{}, fmt.Errorf("open %q: %w", filename, err)
	}
	inputSampleRate, samples, readErr := wav.ReadPCM16(file)
	closeErr := file.Close()
	if readErr != nil {
		return decodeResult{}, readErr
	}
	if closeErr != nil {
		return decodeResult{}, fmt.Errorf("close %q: %w", filename, closeErr)
	}
	if inputSampleRate != sampleRate {
		return decodeResult{}, fmt.Errorf("unsupported WAV sample rate %d Hz: decoder currently requires %d Hz", inputSampleRate, sampleRate)
	}
	startFloat := offsetSeconds * float64(inputSampleRate)
	if startFloat > float64(math.MaxInt) {
		return decodeResult{}, errors.New("-offset is too large")
	}
	startSample := int(math.Round(startFloat))
	needed := wspr.SymbolCount * samplesPerSymbol
	if startSample > len(samples) || len(samples)-startSample < needed {
		return decodeResult{}, fmt.Errorf("WAV does not contain a complete %d-symbol WSPR transmission at offset %.3f seconds", wspr.SymbolCount, offsetSeconds)
	}
	window := samples[startSample : startSample+needed]
	symbols, confidence, err := dsp.Demodulate4FSK(window, int(inputSampleRate), samplesPerSymbol, centerHz)
	if err != nil {
		return decodeResult{}, fmt.Errorf("demodulate WSPR symbols: %w", err)
	}
	syncMatches, err := wspr.SyncBitMatches(symbols)
	if err != nil {
		return decodeResult{}, err
	}
	meanConfidence := 0.0
	for _, value := range confidence {
		meanConfidence += value
	}
	meanConfidence /= float64(len(confidence))
	return decodeResult{
		SampleRate:     inputSampleRate,
		StartSample:    startSample,
		Symbols:        symbols,
		SyncMatches:    syncMatches,
		MeanConfidence: meanConfidence,
	}, nil
}

func formatSymbols(symbols []byte) string {
	var b strings.Builder
	b.Grow(len(symbols))
	for _, symbol := range symbols {
		b.WriteByte('0' + symbol)
	}
	return b.String()
}

func runEncode(args []string) error {
	fs := flag.NewFlagSet("encode", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)

	callsign := fs.String("call", "", "callsign (standard or compound, depending on -type)")
	locator := fs.String("grid", "", "4-character locator for Type 1; 6-character locator for Type 3; omit for Type 2")
	messageType := fs.String("type", "auto", "WSPR message type: auto, 1, 2 or 3 (default auto)")
	power := fs.Int("power", -1, "transmit power in dBm (0..60)")
	output := fs.String("output", "wspr.wav", "output WAV file; use - for standard output")
	tone := fs.Float64("tone", defaultCenterToneHz, "centre audio frequency in Hz (default 1500)")
	amplitude := fs.Float64("amplitude", defaultAmplitude, "audio amplitude from 0.0 to 1.0")

	fs.Usage = func() {
		fmt.Fprintf(fs.Output(), `Usage:
  glenda-wspr encode -call CALL -power DBM [-type auto|1|2|3] [-grid GRID] [-output FILE]

Options:
`)
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("unexpected positional arguments; see -help")
	}
	if *callsign == "" || *power < 0 {
		return errors.New("-call and -power are required; see -help")
	}
	selectedType, err := selectMessageType(*messageType, *callsign, *locator)
	if err != nil {
		return err
	}
	if selectedType == "1" && *locator == "" {
		return errors.New("-grid is required for WSPR Type 1")
	}
	if selectedType == "2" && *locator != "" {
		return errors.New("WSPR Type 2 does not carry a locator; omit -grid")
	}
	if selectedType == "3" && *locator == "" {
		return errors.New("a six-character -grid is required for WSPR Type 3")
	}
	if math.IsNaN(*tone) || math.IsInf(*tone, 0) {
		return errors.New("-tone must be a finite frequency")
	}
	lowestTone := *tone - 1.5*toneSpacingHz
	highestTone := *tone + 1.5*toneSpacingHz
	if lowestTone <= 0 || highestTone >= float64(sampleRate)/2 {
		return fmt.Errorf("-tone must keep all four WSPR tones between 0 and %d Hz", sampleRate/2)
	}
	if math.IsNaN(*amplitude) || math.IsInf(*amplitude, 0) || *amplitude <= 0 || *amplitude > 1 {
		return errors.New("-amplitude must be greater than 0 and at most 1")
	}

	effectivePower, err := wspr.EffectivePower(*power)
	if err != nil {
		return err
	}
	var symbols []byte
	switch selectedType {
	case "1":
		symbols, err = wspr.EncodeType1(*callsign, *locator, *power)
	case "2":
		symbols, err = wspr.EncodeType2(*callsign, *power)
	case "3":
		symbols, err = wspr.EncodeType3(*callsign, *locator, *power)
	}
	if err != nil {
		return err
	}
	samples := modulate(symbols, *tone, *amplitude)

	var out io.Writer
	var file *os.File
	if *output == "-" {
		out = os.Stdout
	} else {
		file, err = os.Create(*output)
		if err != nil {
			return fmt.Errorf("create %q: %w", *output, err)
		}
		out = file
	}

	writeErr := wav.WritePCM16(out, sampleRate, samples)
	if file != nil {
		closeErr := file.Close()
		if writeErr == nil {
			writeErr = closeErr
		}
	}
	if writeErr != nil {
		return writeErr
	}

	if *output == "-" {
		if selectedType == "2" {
			fmt.Fprintf(os.Stderr, "Wrote WSPR Type 2 WAV to stdout: %s, %d dBm (encoded as %d dBm), %d symbols, %.3f seconds\n",
				*callsign, *power, effectivePower, len(symbols), secondsPerMessage)
		} else {
			fmt.Fprintf(os.Stderr, "Wrote WSPR Type %s WAV to stdout: %s %s, %d dBm (encoded as %d dBm), %d symbols, %.3f seconds\n",
				selectedType, *callsign, *locator, *power, effectivePower, len(symbols), secondsPerMessage)
		}
	} else {
		fmt.Printf("Wrote %s\n", *output)
		fmt.Printf("  Type:      WSPR Type %s\n", selectedType)
		fmt.Printf("  Callsign:  %s\n", *callsign)
		if selectedType != "2" {
			fmt.Printf("  Locator:   %s\n", strings.ToUpper(strings.TrimSpace(*locator)))
		}
		fmt.Printf("  Power:     %d dBm (encoded as %d dBm)\n", *power, effectivePower)
		fmt.Printf("  Symbols:   %d\n", len(symbols))
		fmt.Printf("  Audio:     mono PCM16, %d Hz, %.3f Hz centre frequency\n", sampleRate, *tone)
		fmt.Printf("  Tones:     %.3f - %.3f Hz\n", lowestTone, highestTone)
		fmt.Printf("  Duration:  %.3f seconds\n", secondsPerMessage)
	}
	return nil
}

func modulate(symbols []byte, centerToneHz, amplitude float64) []int16 {
	samples := make([]int16, len(symbols)*samplesPerSymbol)
	phase := 0.0
	const twoPi = 2 * math.Pi
	amplitudeScale := amplitude * 32767.0
	dst := 0

	for _, symbol := range symbols {
		frequency := toneFrequency(centerToneHz, symbol)
		phaseStep := twoPi * frequency / sampleRate
		for i := 0; i < samplesPerSymbol; i++ {
			value := math.Sin(phase) * amplitudeScale
			samples[dst] = int16(math.Round(value))
			dst++
			phase += phaseStep
			if phase >= twoPi {
				phase -= twoPi
			}
		}
	}
	return samples
}

// toneFrequency returns the audio frequency for one of the four WSPR symbols.
// The supplied frequency is the centre of the four-tone set, not the lowest
// tone. WSPR tone spacing is sampleRate/samplesPerSymbol.
func toneFrequency(centerToneHz float64, symbol byte) float64 {
	return centerToneHz + (float64(symbol)-1.5)*toneSpacingHz
}

// selectMessageType resolves the explicit type or the CLI's automatic mode.
// A six-character locator takes precedence because Type 3 can hash either a
// standard or compound callsign.
func selectMessageType(requested, callsign, locator string) (string, error) {
	selected := strings.ToLower(strings.TrimSpace(requested))
	if selected == "auto" {
		switch {
		case len(strings.TrimSpace(locator)) == 6:
			selected = "3"
		case strings.Contains(callsign, "/"):
			selected = "2"
		default:
			selected = "1"
		}
	}
	if selected != "1" && selected != "2" && selected != "3" {
		return "", errors.New("-type must be auto, 1, 2 or 3")
	}
	return selected, nil
}
