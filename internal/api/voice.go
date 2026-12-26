package api

// Voice is GET /voice: local speech-to-text with whisper.cpp's
// whisper-server, as this machine has it set up.
type Voice struct {
	// Engine is the whisper-server binary's path; empty when none was found.
	Engine string `json:"engine,omitempty"`
	// Brew says Homebrew is here, so setup can install the engine.
	Brew bool `json:"brew"`
	// FFmpeg says audio other than 16 kHz mono WAV can be converted.
	FFmpeg bool         `json:"ffmpeg"`
	Models []VoiceModel `json:"models"`
	// Model is the chosen model's name.
	Model string `json:"model"`
	// Ready says whisper-server is running with the model loaded.
	Ready bool `json:"ready"`
	// Setup is the setup running now, if any.
	Setup *VoiceSetup `json:"setup,omitempty"`
	// Error is why the last setup or transcription failed.
	Error string `json:"error,omitempty"`
}

// VoiceModel is a Whisper model Lasagna can set up.
type VoiceModel struct {
	Name        string `json:"name"`
	Label       string `json:"label"`
	Size        int64  `json:"size"`
	Recommended bool   `json:"recommended,omitempty"`
	Installed   bool   `json:"installed"`
}

// VoiceSetup is a setup's progress: installing the engine (Line is brew's
// last line of output), then downloading the model (Done of Total bytes).
type VoiceSetup struct {
	Model string `json:"model"`
	Phase string `json:"phase"`
	Line  string `json:"line,omitempty"`
	Done  int64  `json:"done,omitempty"`
	Total int64  `json:"total,omitempty"`
}

// Voice setup phases.
const (
	VoiceEngine     = "engine"
	VoiceModelPhase = "model"
)

// VoiceChoice is POST /voice/setup and PUT /voice/model.
type VoiceChoice struct {
	Model string `json:"model"`
}

// Transcript is POST /voice/transcribe's answer.
type Transcript struct {
	Text   string `json:"text"`
	TookMS int64  `json:"took_ms"`
}
