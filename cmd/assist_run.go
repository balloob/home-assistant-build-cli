package cmd

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/home-assistant/hab/client"
	"github.com/home-assistant/hab/output"
	"github.com/spf13/cobra"
)

// assistRunTimeout is the limit that Home Assistant sets by default.
const assistRunTimeout = 5 * time.Minute

type assistRunFlags struct {
	sentence, audio, output string
	timeout                 time.Duration
	plan, dryRun            bool
}

func init() {
	assistCmd.AddCommand(newAssistRunCommand())
}

func newAssistRunCommand() *cobra.Command {
	f := &assistRunFlags{}
	cmd := &cobra.Command{
		Use:   "run [pipeline_id]",
		Short: "Run an Assist pipeline and print its events",
		Long: `Run an Assist pipeline with a text or a recording, wait until it ends, and
print its events. Without an ID, the preferred pipeline runs.

--sentence starts with the conversation agent. --audio starts with speech-to-text
and takes a mono 16-bit PCM WAV file. --output also runs text-to-speech and
saves the spoken answer to a new file; without it, the run stops after the
conversation agent.

The agent acts on what it understands, so a run can control devices. A run
that reports an error fails the command, with the events in the error details.`,
		Example: `  hab assist run --sentence "what time is it" --json
  hab assist run <pipeline_id> --audio command.wav --output reply.mp3`,
		Args:        cobra.MaximumNArgs(1),
		Annotations: map[string]string{"hab.local_preview": "true"},
		RunE: func(cmd *cobra.Command, args []string) error {
			pipeline := ""
			if len(args) > 0 {
				pipeline = args[0]
			}
			return runAssistPipeline(cmd, pipeline, f)
		},
	}
	cmd.Flags().StringVar(&f.sentence, "sentence", "", "Sentence for the conversation agent")
	cmd.Flags().StringVar(&f.audio, "audio", "", "Recording of a sentence: a mono 16-bit PCM WAV file")
	cmd.Flags().StringVarP(&f.output, "output", "o", "", "Save the spoken answer to this path (must not exist)")
	cmd.Flags().DurationVar(&f.timeout, "timeout", assistRunTimeout, "Maximum time to wait for the run")
	registerMutationPlanFlags(cmd, &f.plan, &f.dryRun)
	mergeSchemaAnnotation(cmd, SchemaAnnotation{
		SideEffect:   "write",
		OutputMode:   "json_envelope",
		Capabilities: []string{"auth", "ws", "rest"},
		GuideTopic:   "management",
		InputSources: []string{"args", "flags"},
		FlagConstraints: []SchemaFlagConstraint{
			{Type: "mutually_exclusive", Flags: []string{"sentence", "audio"}, Description: "Give the sentence as text or as a recording."},
			{Type: "at_least_one", Flags: []string{"sentence", "audio"}, Description: "Give the sentence as text or as a recording."},
		},
	})
	return cmd
}

func runAssistPipeline(cmd *cobra.Command, pipeline string, f *assistRunFlags) error {
	params, audio, chunkSize, err := assistRunRequest(pipeline, f)
	if err != nil {
		return err
	}
	textMode := getTextMode()
	if planRequested(f.plan, f.dryRun) {
		target := "the preferred pipeline"
		if pipeline != "" {
			target = pipeline
		}
		printMutationPlan(MutationPlan{
			WouldChange: true,
			Target:      map[string]any{"pipeline": target},
			Inputs:      map[string]any{"start_stage": params["start_stage"], "end_stage": params["end_stage"]},
			Steps:       []string{"Run the Assist pipeline and collect its events."},
			Risks:       []string{"The conversation agent can control devices."},
		}, textMode, "assist")
		return nil
	}

	signalCtx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(signalCtx, f.timeout)
	defer cancel()
	ws, err := getWSClientContext(ctx)
	if err != nil {
		return err
	}
	defer func() {
		if err := ws.Close(); err != nil {
			noteWarning("Assist connection close failed.")
		}
	}()
	ws.Timeout = f.timeout
	events, err := ws.RunAssistPipeline(ctx, params, audio, chunkSize)
	if err != nil {
		return assistRunError(managementMutationError(err), events)
	}
	if event := findAssistEvent(events, "error"); event != nil {
		code, _ := event["code"].(string)
		message, _ := event["message"].(string)
		return assistRunError(&client.APIError{Code: code, Message: "the pipeline run failed: " + message, Category: "api"}, events)
	}

	result := map[string]any{"events": events}
	if f.output != "" {
		size, err := downloadAssistAnswer(ctx, events, f)
		if err != nil {
			return assistRunError(err, events)
		}
		result["output"] = map[string]any{"path": f.output, "bytes": size}
	}
	if textMode {
		// Text tables cut columns, rows and nested values.
		return printIndentedJSON(result)
	}
	output.PrintOutputWithContext(result, false, "", output.EnvelopeContext{Operation: "run", ResourceType: "assist"})
	return nil
}

// assistRunRequest checks the flags and returns the fields of the run command
// and the samples to send.
func assistRunRequest(pipeline string, f *assistRunFlags) (params map[string]any, audio []byte, chunkSize int, err error) {
	if (f.sentence == "") == (f.audio == "") {
		return nil, nil, 0, inputErrorf("provide either --sentence or --audio")
	}
	if f.timeout <= 0 {
		return nil, nil, 0, inputErrorf("--timeout must be positive")
	}
	params = map[string]any{"start_stage": "intent", "end_stage": "intent", "input": map[string]any{"text": f.sentence}, "timeout": f.timeout.Seconds()}
	if pipeline != "" {
		params["pipeline"] = pipeline
	}
	if f.output != "" {
		// Checked before the run, which can control devices.
		if _, err := os.Lstat(f.output); err == nil {
			return nil, nil, 0, inputErrorf("output file already exists")
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, nil, 0, err
		}
		params["end_stage"] = "tts"
	}
	if f.audio != "" {
		data, err := os.ReadFile(f.audio)
		if err != nil {
			return nil, nil, 0, err
		}
		sampleRate, samples, err := parseSpeechWAV(data)
		if err != nil {
			return nil, nil, 0, inputErrorf("%s: %s", f.audio, err)
		}
		params["start_stage"] = "stt"
		params["input"] = map[string]any{"sample_rate": sampleRate}
		audio = samples
		chunkSize = max(sampleRate/10, 1) * 2 // 100 ms
	}
	return params, audio, chunkSize, nil
}

// parseSpeechWAV returns the sample rate and the samples of a WAV file in the
// format that Assist takes. Home Assistant converts the sample rate.
func parseSpeechWAV(data []byte) (sampleRate int, samples []byte, err error) {
	if len(data) < 12 || string(data[:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
		return 0, nil, fmt.Errorf("not a WAV file")
	}
	for rest := data[12:]; len(rest) >= 8; {
		name, size := string(rest[:4]), int(binary.LittleEndian.Uint32(rest[4:8]))
		rest = rest[8:]
		// A recorder that streams its output does not know the final size.
		chunk := rest[:min(size, len(rest))]
		switch name {
		case "fmt ":
			if len(chunk) < 16 {
				return 0, nil, fmt.Errorf("damaged WAV file")
			}
			format, channels, bits := binary.LittleEndian.Uint16(chunk), binary.LittleEndian.Uint16(chunk[2:]), binary.LittleEndian.Uint16(chunk[14:])
			// An extensible header holds the real format in its subformat.
			if format == 0xFFFE && len(chunk) >= 26 {
				format = binary.LittleEndian.Uint16(chunk[24:])
			}
			if format != 1 || channels != 1 || bits != 16 {
				return 0, nil, fmt.Errorf("need mono 16-bit PCM audio, such as from 'ffmpeg -i <input> -ac 1 -ar 16000 -c:a pcm_s16le command.wav'")
			}
			sampleRate = int(binary.LittleEndian.Uint32(chunk[4:]))
		case "data":
			samples = bytes.Clone(chunk[:len(chunk)&^1])
		}
		rest = rest[min(size+size%2, len(rest)):]
	}
	if sampleRate == 0 || len(samples) == 0 {
		return 0, nil, fmt.Errorf("the WAV file has no audio")
	}
	return sampleRate, samples, nil
}

// findAssistEvent returns the data of the first event of a type, or nil.
func findAssistEvent(events []map[string]any, eventType string) map[string]any {
	for _, event := range events {
		if event["type"] == eventType {
			data, _ := event["data"].(map[string]any)
			if data == nil {
				data = map[string]any{}
			}
			return data
		}
	}
	return nil
}

func downloadAssistAnswer(ctx context.Context, events []map[string]any, f *assistRunFlags) (int64, error) {
	answer, _ := findAssistEvent(events, "tts-end")["tts_output"].(map[string]any)
	path, _ := answer["url"].(string)
	endpoint, ok := strings.CutPrefix(path, "/api/")
	if !ok {
		return 0, client.NewError(client.ErrCodeAPIError, "the pipeline gave no spoken answer")
	}
	rest, err := getAuthManager().GetRestClient()
	if err != nil {
		return 0, err
	}
	rest.Timeout = f.timeout
	noteTransport("rest")
	return rest.DownloadFile(ctx, endpoint, nil, f.output)
}

// assistRunError adds the events to an error, so the stages that did run show.
func assistRunError(err error, events []map[string]any) error {
	if len(events) == 0 {
		return err
	}
	var apiErr *client.APIError
	if !errors.As(err, &apiErr) {
		code, message, _ := classifyError(err)
		apiErr = &client.APIError{Code: code, Message: message}
	}
	if apiErr.Details == nil {
		apiErr.Details = map[string]any{}
	}
	apiErr.Details["events"] = events
	return apiErr
}
