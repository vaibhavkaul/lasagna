package api

// NativeInquiry is the public question in a Codex asynchronous message.
// Chat already shows the text. Only the latest open interaction needs choices.
type NativeInquiry struct {
	Title   string   `json:"title"`
	Options []string `json:"options"`
}
