package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"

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
  glenda-wspr encode -call CALL -grid GRID -power DBM -output FILE
  glenda-wspr version

Commands:
  encode    Encode a WSPR Type 1 message to a mono PCM WAV file
  version   Print version information

Use "glenda-wspr encode -help" for encode options.
`, version)
}

func runEncode(args []string) error {
	fs := flag.NewFlagSet("encode", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)

	callsign := fs.String("call", "", "standard callsign (Type 1)")
	locator := fs.String("grid", "", "four-character Maidenhead locator")
	power := fs.Int("power", -1, "transmit power in dBm (0..60)")
	output := fs.String("output", "wspr.wav", "output WAV file; use - for standard output")
	tone := fs.Float64("tone", defaultCenterToneHz, "centre audio frequency in Hz (default 1500)")
	amplitude := fs.Float64("amplitude", defaultAmplitude, "audio amplitude from 0.0 to 1.0")

	fs.Usage = func() {
		fmt.Fprintf(fs.Output(), `Usage:
  glenda-wspr encode -call CALL -grid GRID -power DBM [-output FILE]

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
	if *callsign == "" || *locator == "" || *power < 0 {
		return errors.New("-call, -grid, and -power are required; see -help")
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
	symbols, err := wspr.EncodeType1(*callsign, *locator, *power)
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
		fmt.Fprintf(os.Stderr, "Wrote WSPR Type 1 WAV to stdout: %s %s %d dBm (encoded as %d dBm), %d symbols, %.3f seconds\n",
			*callsign, *locator, *power, effectivePower, len(symbols), secondsPerMessage)
	} else {
		fmt.Printf("Wrote %s\n", *output)
		fmt.Printf("  Callsign:  %s\n", *callsign)
		fmt.Printf("  Locator:   %s\n", *locator)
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
