package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"sort"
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
	case "inspect":
		err = runInspect(os.Args[2:])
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
  glenda-wspr decode -input FILE [-decoder wsprd|legacy|compare] [-json]
  glenda-wspr decode -input FILE -decoder legacy -search [legacy search options]
  glenda-wspr inspect -input FILE [-json]
  glenda-wspr version

Commands:
  encode    Encode a WSPR Type 1, Type 2 or Type 3 message to a mono PCM WAV file
  decode    Decode a WSPR WAV using the native wsprd port or legacy comparison decoder
  inspect   Measure audio levels in a supported mono PCM16 WAV file
  version   Print version information

Use "glenda-wspr encode -help", "glenda-wspr decode -help" or "glenda-wspr inspect -help" for command options.
`, version)
}

// runDecode selects the native wsprd receive chain, the previous experimental
// decoder, or both for a side-by-side comparison. The native decoder is the
// default; legacy remains available explicitly for diagnostics.
func runDecode(args []string) error {
	fs := flag.NewFlagSet("decode", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	input := fs.String("input", "", "input WAV file (mono PCM16, 12000 Hz)")
	decoder := fs.String("decoder", "wsprd", "decoder implementation: wsprd (default), legacy, or compare")
	tone := fs.Float64("tone", defaultCenterToneHz, "centre audio frequency in Hz (default 1500; used without -search)")
	offset := fs.Float64("offset", 0, "seconds from start of WAV to first WSPR symbol (default 0; used without -search)")
	search := fs.Bool("search", false, "scan the complete WAV for WSPR candidates (legacy decoder only)")
	minFrequency := fs.Float64("min-frequency", 1300, "minimum centre audio frequency for -search (Hz)")
	maxFrequency := fs.Float64("max-frequency", 1700, "maximum centre audio frequency for -search (Hz)")
	timeStep := fs.Int("time-step-ms", 100, "coarse timing-search step for -search (milliseconds)")
	maxCandidates := fs.Int("max-candidates", 24, "maximum candidates to acquire, refine and decode (1..200)")
	jsonOutput := fs.Bool("json", false, "emit machine-readable JSON (legacy aligned mode does not support JSON)")
	refineTimeRadius := fs.Int("refine-time-radius-ms", 50, "local timing refinement radius (milliseconds)")
	refineTimeStep := fs.Int("refine-time-step-ms", 25, "local timing refinement step (milliseconds)")
	refineFrequencyRadius := fs.Float64("refine-frequency-radius-hz", 0.4, "local frequency refinement radius (Hz)")
	refineFrequencyStep := fs.Float64("refine-frequency-step-hz", 0.2, "local frequency refinement step (Hz)")
	refinePilots := fs.Int("refine-pilots", 24, "number of known sync symbols used during local refinement")
	dedupFrequency := fs.Float64("dedup-frequency-hz", 4.5, "frequency separation below which candidates may be duplicates")
	dedupTimeMS := fs.Int("dedup-time-ms", 2000, "time separation below which candidates may be duplicates (milliseconds)")
	wsprdCandidates := fs.Int("wsprd-candidates", 200, "maximum spectral candidates acquired by the native wsprd decoder (1..200)")
	wsprdFineCandidates := fs.Int("wsprd-max-fine-candidates", 200, "maximum candidates receiving fine synchronization per pass (default 200; lower for speed)")
	wsprdPasses := fs.Int("wsprd-passes", 3, "maximum native wsprd decode passes (1..5)")
	wsprdWideband := fs.Bool("wsprd-wideband", false, "use the wider +/-150 Hz native wsprd acquisition range")
	wsprdMoreCandidates := fs.Bool("wsprd-more-candidates", false, "enable wsprd's additional every-third-bin candidate acquisition")
	wsprdQuick := fs.Bool("wsprd-quick", false, "disable wsprd's timing-jitter search (quick mode; lower sensitivity)")
	wsprdFanoMaxCycles := fs.Uint("wsprd-fano-max-cycles-per-bit", 10000, "maximum Fano decoder iterations per input bit (default 10000; lower values can reduce sensitivity)")
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(), `Usage:
  glenda-wspr decode -input FILE [-decoder wsprd|legacy|compare] [-json]
  glenda-wspr decode -input FILE -decoder legacy -search [legacy search options]

Decoder selection:
  wsprd     Native Go port of the WSJT-X receive chain; default, searches automatically.
  legacy    Previous experimental decoder; select explicitly for diagnostics.
  compare   Run legacy search and native wsprd on the same WAV; -json emits one combined report.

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
	if *decoder != "legacy" && *decoder != "wsprd" && *decoder != "compare" {
		return errors.New("-decoder must be legacy, wsprd, or compare")
	}

	if *decoder == "wsprd" || *decoder == "compare" {
		if *tone != defaultCenterToneHz {
			return fmt.Errorf("the native wsprd decoder uses a fixed %.0f Hz channel centre; -tone is only supported by the legacy decoder", defaultCenterToneHz)
		}
		if *offset != 0 {
			return errors.New("the native wsprd decoder searches the complete recording; -offset is only supported by the legacy decoder")
		}
		if *search && *decoder == "wsprd" {
			return errors.New("the native wsprd decoder searches automatically; use -decoder legacy to use -search")
		}
	}

	if *decoder == "wsprd" {
		options, err := makeWSPRDecoderOptions(*wsprdCandidates, *wsprdFineCandidates, *wsprdPasses, *wsprdWideband, *wsprdMoreCandidates, *wsprdFanoMaxCycles)
		if err != nil {
			return err
		}
		if *wsprdQuick {
			options.JitterOffsets = []int{0}
		}
		report, err := buildWSPRDecoderReport(*input, options)
		if err != nil {
			return err
		}
		return writeWSPRDecoderReport(report, *jsonOutput)
	}

	if *decoder == "compare" {
		if *dedupTimeMS <= 0 {
			return errors.New("-dedup-time-ms must be positive")
		}
		legacyOptions := dsp.DefaultSearchOptions()
		legacyOptions.MinCenterHz = *minFrequency
		legacyOptions.MaxCenterHz = *maxFrequency
		legacyOptions.TimeStepMS = *timeStep
		legacyOptions.MaxCandidates = *maxCandidates
		legacyOptions.RefineTimeRadiusMS = *refineTimeRadius
		legacyOptions.RefineTimeStepMS = *refineTimeStep
		legacyOptions.RefineFrequencyRadius = *refineFrequencyRadius
		legacyOptions.RefineFrequencyStep = *refineFrequencyStep
		legacyOptions.RefinePilotCount = *refinePilots
		legacyOptions.DedupFrequencyHz = *dedupFrequency
		legacyOptions.DedupTimeSeconds = float64(*dedupTimeMS) / 1000
		legacyReport, err := buildLegacySearchReport(*input, legacyOptions)
		if err != nil {
			return err
		}
		wsprdOptions, err := makeWSPRDecoderOptions(*wsprdCandidates, *wsprdFineCandidates, *wsprdPasses, *wsprdWideband, *wsprdMoreCandidates, *wsprdFanoMaxCycles)
		if err != nil {
			return err
		}
		if *wsprdQuick {
			wsprdOptions.JitterOffsets = []int{0}
		}
		wsprdReport, err := buildWSPRDecoderReport(*input, wsprdOptions)
		if err != nil {
			return err
		}
		comparison := decoderComparisonReport{Decoder: "compare", Input: *input, Legacy: legacyReport, WSPR: wsprdReport}
		if *jsonOutput {
			encoder := json.NewEncoder(os.Stdout)
			encoder.SetIndent("", "  ")
			return encoder.Encode(comparison)
		}
		fmt.Println("=== Legacy experimental decoder ===")
		if err := writeLegacySearchReport(legacyReport, false); err != nil {
			return err
		}
		fmt.Println("\n=== Native wsprd decoder ===")
		return writeWSPRDecoderReport(wsprdReport, false)
	}

	if *search {
		if *dedupTimeMS <= 0 {
			return errors.New("-dedup-time-ms must be positive")
		}
		opts := dsp.DefaultSearchOptions()
		opts.MinCenterHz = *minFrequency
		opts.MaxCenterHz = *maxFrequency
		opts.TimeStepMS = *timeStep
		opts.MaxCandidates = *maxCandidates
		opts.RefineTimeRadiusMS = *refineTimeRadius
		opts.RefineTimeStepMS = *refineTimeStep
		opts.RefineFrequencyRadius = *refineFrequencyRadius
		opts.RefineFrequencyStep = *refineFrequencyStep
		opts.RefinePilotCount = *refinePilots
		opts.DedupFrequencyHz = *dedupFrequency
		opts.DedupTimeSeconds = float64(*dedupTimeMS) / 1000
		return runSearchWAV(*input, opts, *jsonOutput)
	}
	if *jsonOutput {
		return errors.New("-json requires -search")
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
	fmt.Println("Message decoding:    use -search to run soft-decision FEC/payload decoding on acquired candidates")
	fmt.Println("Note: input must be symbol-aligned; use -search for coarse timing/frequency acquisition.")
	return nil
}

// runSearchWAV scans complete 162-symbol windows for candidate centre
// frequencies and symbol start times, then attempts FEC and payload decoding
// for each candidate. Acquisition remains coarse, so false candidates can
// still occur and real signals may be missed.
type candidateReport struct {
	Index                     int            `json:"index"`
	QualityRank               int            `json:"quality_rank"`
	QualityScore              float64        `json:"quality_score"`
	SearchRank                float64        `json:"search_rank"`
	StartSeconds              float64        `json:"start_seconds"`
	StartSample               int            `json:"start_sample"`
	CoarseStartSample         int            `json:"coarse_start_sample"`
	CenterHz                  float64        `json:"center_hz"`
	CoarseCenterHz            float64        `json:"coarse_center_hz"`
	FrequencyShiftHz          float64        `json:"frequency_shift_hz"`
	FrequencyConsistency      float64        `json:"frequency_consistency"`
	Refined                   bool           `json:"refined"`
	RefinementScore           float64        `json:"refinement_score"`
	SyncEnergyScore           float64        `json:"sync_energy_score"`
	PeakRatio                 float64        `json:"peak_ratio"`
	HardSyncMatches           int            `json:"hard_sync_matches"`
	MeanToneConfidence        float64        `json:"mean_tone_confidence"`
	SyncQualityComponent      float64        `json:"sync_quality_component"`
	ToneQualityComponent      float64        `json:"tone_quality_component"`
	FrequencyQualityComponent float64        `json:"frequency_quality_component"`
	FanoQualityComponent      float64        `json:"fano_quality_component"`
	PayloadQualityComponent   float64        `json:"payload_quality_component"`
	FECStatus                 string         `json:"fec_status"`
	FECError                  string         `json:"fec_error,omitempty"`
	FanoCompleted             bool           `json:"fano_completed"`
	FanoPathMetric            *int           `json:"fano_path_metric"`
	FanoMetricPerInputBit     *float64       `json:"fano_metric_per_input_bit"`
	Message                   *messageReport `json:"message,omitempty"`
}

type messageReport struct {
	Type       int    `json:"type"`
	Callsign   string `json:"callsign,omitempty"`
	Locator    string `json:"locator,omitempty"`
	PowerDBm   int    `json:"power_dbm"`
	CallHash15 uint16 `json:"call_hash_15,omitempty"`
}

type searchReport struct {
	Input                   string            `json:"input"`
	DurationSeconds         float64           `json:"duration_seconds"`
	MinFrequencyHz          float64           `json:"min_frequency_hz"`
	MaxFrequencyHz          float64           `json:"max_frequency_hz"`
	MaxCandidates           int               `json:"max_candidates"`
	FrequencyStepHz         float64           `json:"frequency_step_hz"`
	CoarseTimeStepMS        int               `json:"coarse_time_step_ms"`
	TimeOffsetsTried        int               `json:"time_offsets_tried"`
	FrequencyBins           int               `json:"frequency_bins"`
	PilotSymbols            int               `json:"pilot_symbols"`
	RefinedCandidates       int               `json:"refined_candidates"`
	RefineTimeRadiusMS      int               `json:"refine_time_radius_ms"`
	RefineTimeStepMS        int               `json:"refine_time_step_ms"`
	RefineFrequencyRadiusHz float64           `json:"refine_frequency_radius_hz"`
	RefineFrequencyStepHz   float64           `json:"refine_frequency_step_hz"`
	RefinePilotCount        int               `json:"refine_pilot_count"`
	DedupFrequencyHz        float64           `json:"dedup_frequency_hz"`
	DedupTimeSeconds        float64           `json:"dedup_time_seconds"`
	Candidates              []candidateReport `json:"candidates"`
	DecodedCount            int               `json:"decoded_count"`
}

func runSearchWAV(filename string, opts dsp.SearchOptions, jsonOutput bool) error {
	report, err := buildLegacySearchReport(filename, opts)
	if err != nil {
		return err
	}
	return writeLegacySearchReport(report, jsonOutput)
}

func buildLegacySearchReport(filename string, opts dsp.SearchOptions) (searchReport, error) {
	file, err := os.Open(filename)
	if err != nil {
		return searchReport{}, fmt.Errorf("open %q: %w", filename, err)
	}
	inputSampleRate, samples, readErr := wav.ReadPCM16(file)
	closeErr := file.Close()
	if readErr != nil {
		return searchReport{}, readErr
	}
	if closeErr != nil {
		return searchReport{}, fmt.Errorf("close %q: %w", filename, closeErr)
	}
	if inputSampleRate != sampleRate {
		return searchReport{}, fmt.Errorf("unsupported WAV sample rate %d Hz: decoder currently requires %d Hz", inputSampleRate, sampleRate)
	}
	result, err := dsp.SearchWSPR(samples, int(inputSampleRate), samplesPerSymbol, wspr.SyncSequence(), opts)
	if err != nil {
		return searchReport{}, fmt.Errorf("search WAV: %w", err)
	}

	report := searchReport{
		Input:                   filename,
		DurationSeconds:         float64(len(samples)) / float64(inputSampleRate),
		MinFrequencyHz:          opts.MinCenterHz,
		MaxFrequencyHz:          opts.MaxCenterHz,
		MaxCandidates:           opts.MaxCandidates,
		FrequencyStepHz:         result.FrequencyStepHz,
		CoarseTimeStepMS:        opts.TimeStepMS,
		TimeOffsetsTried:        result.TimeOffsetsTried,
		FrequencyBins:           result.FrequencyBins,
		PilotSymbols:            result.PilotSymbols,
		RefinedCandidates:       result.RefinedCandidates,
		RefineTimeRadiusMS:      opts.RefineTimeRadiusMS,
		RefineTimeStepMS:        opts.RefineTimeStepMS,
		RefineFrequencyRadiusHz: opts.RefineFrequencyRadius,
		RefineFrequencyStepHz:   opts.RefineFrequencyStep,
		RefinePilotCount:        opts.RefinePilotCount,
		DedupFrequencyHz:        opts.DedupFrequencyHz,
		DedupTimeSeconds:        opts.DedupTimeSeconds,
		Candidates:              make([]candidateReport, 0, len(result.Candidates)),
	}
	for i, candidate := range result.Candidates {
		item := candidateReport{
			Index:                i + 1,
			SearchRank:           candidate.SearchRank,
			StartSeconds:         candidate.StartSeconds,
			StartSample:          candidate.StartSample,
			CoarseStartSample:    candidate.CoarseStartSample,
			CenterHz:             candidate.CenterHz,
			CoarseCenterHz:       candidate.CoarseCenterHz,
			FrequencyShiftHz:     candidate.FrequencyShiftHz,
			FrequencyConsistency: candidate.FrequencyConsistency,
			Refined:              candidate.Refined,
			RefinementScore:      candidate.RefinementScore,
			SyncEnergyScore:      candidate.SyncEnergyScore,
			PeakRatio:            candidate.PeakRatio,
			HardSyncMatches:      candidate.HardSyncMatches,
			MeanToneConfidence:   candidate.MeanToneConfidence,
			FECStatus:            "rejected",
		}
		decoded, decodeErr := decodeCandidate(samples, int(inputSampleRate), candidate)
		if decoded.FanoCompleted {
			metric := decoded.FanoPathMetric
			metricPerBit := wspr.FanoMetricPerInputBit(metric)
			item.FanoCompleted = true
			item.FanoPathMetric = &metric
			item.FanoMetricPerInputBit = &metricPerBit
		}
		if decodeErr != nil {
			item.FECError = decodeErr.Error()
		} else {
			item.FECStatus = "unconfirmed"
			item.Message = &messageReport{
				Type:       decoded.Message.Type,
				Callsign:   decoded.Message.Callsign,
				Locator:    decoded.Message.Locator,
				PowerDBm:   decoded.Message.PowerDBm,
				CallHash15: decoded.Message.CallHash15,
			}
			report.DecodedCount++
		}
		setCandidateQuality(&item)
		report.Candidates = append(report.Candidates, item)
	}
	sort.SliceStable(report.Candidates, func(i, j int) bool {
		if report.Candidates[i].QualityScore == report.Candidates[j].QualityScore {
			return report.Candidates[i].SearchRank > report.Candidates[j].SearchRank
		}
		return report.Candidates[i].QualityScore > report.Candidates[j].QualityScore
	})
	for i := range report.Candidates {
		report.Candidates[i].QualityRank = i + 1
	}
	return report, nil
}

func writeLegacySearchReport(report searchReport, jsonOutput bool) error {
	if jsonOutput {
		encoder := json.NewEncoder(os.Stdout)
		encoder.SetIndent("", "  ")
		return encoder.Encode(report)
	}

	fmt.Printf("WAV:                 %s\n", report.Input)
	fmt.Printf("Duration:            %.3f seconds\n", report.DurationSeconds)
	fmt.Printf("Frequency range:     %.1f..%.1f Hz centre\n", report.MinFrequencyHz, report.MaxFrequencyHz)
	fmt.Printf("Frequency step:      %.4f Hz\n", report.FrequencyStepHz)
	fmt.Printf("Timing step:         %d ms\n", report.CoarseTimeStepMS)
	fmt.Printf("Timing positions:    %d\n", report.TimeOffsetsTried)
	fmt.Printf("Pilot symbols:       %d\n", report.PilotSymbols)
	fmt.Printf("Refined candidates:  %d\n", report.RefinedCandidates)
	fmt.Printf("Refinement:          all selected (max %d); time ±%d ms / %d ms; frequency ±%.2f Hz / %.2f Hz (%d pilots)\n",
		report.MaxCandidates, report.RefineTimeRadiusMS, report.RefineTimeStepMS,
		report.RefineFrequencyRadiusHz, report.RefineFrequencyStepHz, report.RefinePilotCount)
	fmt.Printf("De-duplication:      %.1f Hz / %.1f s\n", report.DedupFrequencyHz, report.DedupTimeSeconds)
	fmt.Printf("Candidates (pre-FEC): %d\n", len(report.Candidates))
	for _, item := range report.Candidates {
		fmt.Printf("\nCandidate %d (quality rank %d)\n", item.Index, item.QualityRank)
		fmt.Printf("  First symbol:      %.3f s (sample %d)\n", item.StartSeconds, item.StartSample)
		fmt.Printf("  Centre frequency:  %.3f Hz\n", item.CenterHz)
		if item.Refined {
			fmt.Printf("  Coarse estimate:   %.3f Hz at sample %d\n", item.CoarseCenterHz, item.CoarseStartSample)
			fmt.Printf("  Refinement score:  %.4f\n", item.RefinementScore)
		}
		fmt.Printf("  Acquisition rank:  %.4f\n", item.SearchRank)
		fmt.Printf("  Quality score:     %.4f\n", item.QualityScore)
		fmt.Printf("  Sync energy score: %.4f\n", item.SyncEnergyScore)
		fmt.Printf("  Frequency support: %.3f\n", item.FrequencyConsistency)
		fmt.Printf("  Frequency shift:   %+.3f Hz\n", item.FrequencyShiftHz)
		fmt.Printf("  Peak ratio:        %.2f\n", item.PeakRatio)
		fmt.Printf("  Hard sync matches: %d/162\n", item.HardSyncMatches)
		fmt.Printf("  Tone confidence:   %.4f\n", item.MeanToneConfidence)
		if item.FanoCompleted {
			fmt.Printf("  Fano path metric:  %d (per input bit %.2f)\n", *item.FanoPathMetric, *item.FanoMetricPerInputBit)
		} else {
			fmt.Printf("  Fano path metric:  unavailable\n")
		}
		if item.FECStatus != "unconfirmed" {
			fmt.Printf("  FEC/payload:       rejected (%s)\n", item.FECError)
			continue
		}
		fmt.Printf("  FEC/payload:       valid (awaiting external confirmation)\n")
		fmt.Printf("  Classification:    UNCONFIRMED (valid FEC/payload; no external reference match)\n")
		fmt.Printf("  WSPR Type:         %d\n", item.Message.Type)
		if item.Message.Type == 3 {
			fmt.Printf("  Callsign hash:     %d (0x%04x)\n", item.Message.CallHash15, item.Message.CallHash15)
		} else {
			fmt.Printf("  Callsign:          %s\n", item.Message.Callsign)
		}
		if item.Message.Locator != "" {
			fmt.Printf("  Locator:           %s\n", item.Message.Locator)
		}
		fmt.Printf("  Power:             %d dBm\n", item.Message.PowerDBm)
	}
	fmt.Printf("\nFEC/payload decodes: %d/%d candidates\n", report.DecodedCount, len(report.Candidates))
	fmt.Println("Note: FEC-valid messages are unconfirmed until matched against an independent reference or another receive report.")
	return nil
}

// decodeCandidate runs soft-decision demodulation, inverse interleaving,
// sequential Fano decoding and WSPR payload validation for one acquired
// candidate. The acquisition stage remains coarse; candidates whose start or
// frequency is not sufficiently accurate may fail FEC and need refinement.
type candidateDecodeResult struct {
	Message        wspr.DecodedMessage
	FanoPathMetric int
	FanoCompleted  bool
}

func decodeCandidate(samples []int16, inputSampleRate int, candidate dsp.SearchCandidate) (candidateDecodeResult, error) {
	needed := wspr.SymbolCount * samplesPerSymbol
	if candidate.StartSample < 0 || candidate.StartSample > len(samples) || len(samples)-candidate.StartSample < needed {
		return candidateDecodeResult{}, errors.New("candidate does not contain a complete WSPR window")
	}
	window := samples[candidate.StartSample : candidate.StartSample+needed]
	interleavedLLR, _, _, err := dsp.Demodulate4FSKSoft(
		window,
		inputSampleRate,
		samplesPerSymbol,
		candidate.CenterHz,
		wspr.SyncSequence(),
	)
	if err != nil {
		return candidateDecodeResult{}, fmt.Errorf("soft demodulation: %w", err)
	}
	codeBitLLR, err := wspr.DeinterleaveSoft(interleavedLLR)
	if err != nil {
		return candidateDecodeResult{}, fmt.Errorf("deinterleave: %w", err)
	}
	word, metric, err := wspr.FanoDecodeSoft(codeBitLLR, 0)
	if err != nil {
		return candidateDecodeResult{}, err
	}
	decoded := candidateDecodeResult{FanoPathMetric: metric, FanoCompleted: true}
	message, err := wspr.UnpackWord(word)
	if err != nil {
		return decoded, fmt.Errorf("payload validation: %w", err)
	}
	decoded.Message = message
	return decoded, nil
}

// setCandidateQuality combines four signal measurements and payload validation.
// This is an ordering heuristic for comparing candidates, not a probability.
func setCandidateQuality(item *candidateReport) {
	item.SyncQualityComponent = clamp01((item.SyncEnergyScore - 0.5) / 0.5)
	item.ToneQualityComponent = clamp01((item.MeanToneConfidence - 0.25) / 0.75)
	item.FrequencyQualityComponent = clamp01(item.FrequencyConsistency)
	if item.FanoMetricPerInputBit != nil {
		// Each input step contains two soft output bits, each capped at 128.
		item.FanoQualityComponent = clamp01(*item.FanoMetricPerInputBit / 256.0)
	}
	if item.FECStatus == "unconfirmed" {
		// A completed FEC path is not enough: the reconstructed WSPR payload
		// must also pass the structural Type 1/2/3 checks.
		item.PayloadQualityComponent = 1
	}
	item.QualityScore = 0.20*item.SyncQualityComponent +
		0.20*item.ToneQualityComponent +
		0.15*item.FrequencyQualityComponent +
		0.20*item.FanoQualityComponent +
		0.25*item.PayloadQualityComponent
}

func clamp01(value float64) float64 {
	if value < 0 {
		return 0
	}
	if value > 1 {
		return 1
	}
	return value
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
