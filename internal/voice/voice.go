// Package voice is local speech-to-text: whisper.cpp's whisper-server with a
// Whisper large-v3-turbo model. A Manager sets it up (the engine through
// Homebrew, the model downloaded and checked), starts the server when a
// Lasagna sets up, when the chosen model changes or a mic opens, keeps it
// warm, and stops it once idle.
package voice

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// Model is a Whisper model Lasagna can set up, pinned to its size and
// sha256.
type Model struct {
	Name, File, Label string
	Size              int64
	SHA256            string
	Recommended       bool
}

// Models are the models offered, the default first.
var Models = []Model{
	{Name: "large-v3-turbo-q5_0", File: "ggml-large-v3-turbo-q5_0.bin", Label: "Large v3 Turbo, compact",
		Size: 574041195, SHA256: "394221709cd5ad1f40c46e6031ca61bce88931e6e088c188294c6d5a55ffa7e2", Recommended: true},
	{Name: "large-v3-turbo", File: "ggml-large-v3-turbo.bin", Label: "Large v3 Turbo, full",
		Size: 1624555275, SHA256: "1fc70f774d38eb169993ac391eea357ef47c88757ef72ee5943879b7e8e2bc69"},
}

// DefaultModel is the model chosen until the user picks one.
var DefaultModel = Models[0].Name

// ModelURL is where models are downloaded from.
const ModelURL = "https://huggingface.co/ggerganov/whisper.cpp/resolve/main/"

// ToolDirs are searched for whisper-server, brew and ffmpeg beyond PATH:
// a daemon started from launchd may not have Homebrew's folder on it.
var ToolDirs = []string{"/opt/homebrew/bin", "/usr/local/bin"}

// IdleAfter is how long the server stays up after its last use, unless the
// config says otherwise.
var IdleAfter = 2 * time.Hour

// Errors the daemon answers with a status of their own.
var (
	ErrUnknownModel = errors.New("unknown voice model")
	ErrBusy         = errors.New("a voice setup is already running")
	ErrNotSetUp     = errors.New("voice isn't set up: open Settings > Voice and click Set up")
	ErrBadAudio     = errors.New("send 16 kHz mono WAV, or install ffmpeg to convert other audio")
)

func modelNamed(name string) (Model, bool) {
	for _, m := range Models {
		if m.Name == name {
			return m, true
		}
	}
	return Model{}, false
}

// Manager is a machine's voice. Dir is <state dir>/voice; the hooks read
// and save the setting and tell the clients of a change.
type Manager struct {
	Dir     string
	BaseURL string // ModelURL unless a test sets it
	// Engine is the configured whisper-server path, Chosen the chosen
	// model; SetChosen saves a new one.
	Engine    func() string
	Chosen    func() string
	SetChosen func(string) error
	// Changed gets the new status whenever it changes.
	Changed func(api.Voice)
	// Idle is the configured idle stop; zero or nil means IdleAfter.
	Idle func() time.Duration

	mu      sync.Mutex
	setup   *api.VoiceSetup
	err     string
	srv     *server
	lastHit time.Time // when download progress last went out

	run sync.Mutex // one transcription at a time
}

type server struct {
	cmd   *exec.Cmd
	port  int
	model string
	idle  *time.Timer
	ready bool // the model is loaded, under Manager.mu
	done  chan struct{}
}

func (m *Manager) modelsDir() string { return filepath.Join(m.Dir, "models") }
func (m *Manager) pidFile() string   { return filepath.Join(m.Dir, "server.pid") }

func (m *Manager) modelPath(md Model) string { return filepath.Join(m.modelsDir(), md.File) }

func (m *Manager) installed(md Model) bool {
	fi, err := os.Stat(m.modelPath(md))
	return err == nil && fi.Size() == md.Size
}

func (m *Manager) chosen() string {
	if c := m.Chosen(); c != "" {
		return c
	}
	return DefaultModel
}

// FindTool finds a program: the configured path when it runs, else PATH
// and ToolDirs.
func FindTool(configured, name string) string {
	if configured != "" {
		if fi, err := os.Stat(configured); err == nil && !fi.IsDir() && fi.Mode()&0o111 != 0 {
			return configured
		}
	}
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	for _, d := range ToolDirs {
		p := filepath.Join(d, name)
		if fi, err := os.Stat(p); err == nil && fi.Mode()&0o111 != 0 {
			return p
		}
	}
	return ""
}

// Status is GET /voice.
func (m *Manager) Status() api.Voice {
	v := api.Voice{Engine: FindTool(m.Engine(), "whisper-server"), Brew: FindTool("", "brew") != "",
		FFmpeg: FindTool("", "ffmpeg") != "", Model: m.chosen(), Models: []api.VoiceModel{}}
	for _, md := range Models {
		v.Models = append(v.Models, api.VoiceModel{Name: md.Name, Label: md.Label, Size: md.Size,
			Recommended: md.Recommended, Installed: m.installed(md)})
	}
	m.mu.Lock()
	if m.setup != nil {
		s := *m.setup
		v.Setup = &s
	}
	v.Error = m.err
	v.Ready = m.srv != nil && m.srv.ready
	m.mu.Unlock()
	return v
}

func (m *Manager) changed() {
	if m.Changed != nil {
		m.Changed(m.Status())
	}
}

// Setup gets the engine (with brew when it's missing) and the model, in
// the background, and chooses the model. Progress goes to Changed.
func (m *Manager) Setup(name string) error {
	md, ok := modelNamed(name)
	if !ok {
		return ErrUnknownModel
	}
	m.mu.Lock()
	if m.setup != nil {
		m.mu.Unlock()
		return ErrBusy
	}
	m.setup, m.err = &api.VoiceSetup{Model: md.Name, Phase: api.VoiceEngine}, ""
	m.mu.Unlock()
	m.changed()
	go func() {
		err := m.doSetup(md)
		m.mu.Lock()
		m.setup = nil
		if err != nil {
			m.err = err.Error()
		}
		m.mu.Unlock()
		m.changed()
	}()
	return nil
}

func (m *Manager) doSetup(md Model) error {
	if FindTool(m.Engine(), "whisper-server") == "" {
		if err := m.installEngine(); err != nil {
			return err
		}
	}
	if !m.installed(md) {
		m.mu.Lock()
		m.setup.Phase, m.setup.Line, m.setup.Total = api.VoiceModelPhase, "", md.Size
		m.mu.Unlock()
		m.changed()
		if err := m.download(md); err != nil {
			return err
		}
	}
	if err := m.SetChosen(md.Name); err != nil {
		return err
	}
	m.restart()
	return nil
}

// installEngine runs `brew install whisper.cpp`, its output as progress.
func (m *Manager) installEngine() error {
	brew := FindTool("", "brew")
	if brew == "" {
		return errors.New("whisper.cpp isn't installed and Homebrew isn't here. Install whisper.cpp (it has whisper-server), then click Set up again")
	}
	cmd := exec.Command(brew, "install", "whisper.cpp")
	cmd.Env = append(os.Environ(), "HOMEBREW_NO_ENV_HINTS=1")
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		return err
	}
	last := ""
	sc := bufio.NewScanner(out)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		last = line
		m.mu.Lock()
		m.setup.Line = line
		m.mu.Unlock()
		m.changed()
	}
	if err := cmd.Wait(); err != nil {
		return fmt.Errorf("brew install whisper.cpp failed: %s", last)
	}
	if FindTool(m.Engine(), "whisper-server") == "" {
		return errors.New("brew installed whisper.cpp, but whisper-server isn't there")
	}
	return nil
}

// download fetches a model into a .part file, resuming one left before,
// checks its size and sha256, and renames it into place.
func (m *Manager) download(md Model) error {
	if err := os.MkdirAll(m.modelsDir(), 0o755); err != nil {
		return err
	}
	part := m.modelPath(md) + ".part"
	f, err := os.OpenFile(part, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	have, err := io.Copy(h, f) // what an earlier try left
	if err != nil {
		return err
	}
	if have > md.Size {
		have = 0
	}
	base := m.BaseURL
	if base == "" {
		base = ModelURL
	}
	// A download that stalls for a minute gives up, so Set up can be
	// clicked again.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stall := time.AfterFunc(time.Minute, cancel)
	defer stall.Stop()
	req, err := http.NewRequestWithContext(ctx, "GET", base+md.File, nil)
	if err != nil {
		return err
	}
	if have > 0 {
		req.Header.Set("Range", "bytes="+strconv.FormatInt(have, 10)+"-")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("couldn't download the model: %w", err)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusPartialContent && have > 0:
	case resp.StatusCode == http.StatusOK:
		// No resume: start over.
		have, h = 0, sha256.New()
		if err := f.Truncate(0); err != nil {
			return err
		}
	default:
		return fmt.Errorf("couldn't download the model: %s", resp.Status)
	}
	if _, err := f.Seek(have, io.SeekStart); err != nil {
		return err
	}
	m.progress(have)
	buf := make([]byte, 1<<20)
	for {
		n, rerr := resp.Body.Read(buf)
		stall.Reset(time.Minute)
		if n > 0 {
			if _, err := f.Write(buf[:n]); err != nil {
				return err
			}
			h.Write(buf[:n])
			have += int64(n)
			m.progress(have)
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return fmt.Errorf("the download stopped: %w. Click Set up to carry on", rerr)
		}
	}
	if have != md.Size || hex.EncodeToString(h.Sum(nil)) != md.SHA256 {
		_ = os.Remove(part)
		return errors.New("the downloaded model didn't match its checksum, so it was deleted. Click Set up to try again")
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(part, m.modelPath(md))
}

// progress records bytes downloaded and tells the clients, at most four
// times a second.
func (m *Manager) progress(done int64) {
	m.mu.Lock()
	m.setup.Done = done
	send := time.Since(m.lastHit) > 250*time.Millisecond || done == m.setup.Total
	if send {
		m.lastHit = time.Now()
	}
	m.mu.Unlock()
	if send {
		m.changed()
	}
}

// Choose makes a model the one transcriptions use.
func (m *Manager) Choose(name string) error {
	if _, ok := modelNamed(name); !ok {
		return ErrUnknownModel
	}
	if err := m.SetChosen(name); err != nil {
		return err
	}
	m.restart()
	m.changed()
	return nil
}

// Remove deletes a model's file, and a partial download of it.
func (m *Manager) Remove(name string) error {
	md, ok := modelNamed(name)
	if !ok {
		return ErrUnknownModel
	}
	m.mu.Lock()
	busy := m.setup != nil && m.setup.Model == name
	m.mu.Unlock()
	if busy {
		return ErrBusy
	}
	m.run.Lock()
	m.mu.Lock()
	s := m.srv
	m.mu.Unlock()
	if s != nil && s.model == name {
		m.stop(s)
	}
	m.run.Unlock()
	for _, p := range []string{m.modelPath(md), m.modelPath(md) + ".part"} {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	m.changed()
	return nil
}

// Transcribe turns audio into text with the chosen model. 16 kHz mono
// 16-bit WAV goes in as it is; other audio is converted with ffmpeg.
// prompt is Whisper's initial prompt: words it should expect.
func (m *Manager) Transcribe(ctx context.Context, audio []byte, prompt string) (string, error) {
	md, _ := modelNamed(m.chosen())
	engine := FindTool(m.Engine(), "whisper-server")
	if engine == "" || !m.installed(md) {
		return "", ErrNotSetUp
	}
	if !IsWAV16kMono(audio) {
		var err error
		if audio, err = convert(ctx, audio); err != nil {
			return "", err
		}
	}
	m.run.Lock()
	defer m.run.Unlock()
	port, err := m.serve(ctx, engine, md)
	if err != nil {
		m.fail(err)
		return "", err
	}
	text, err := inference(ctx, port, audio, prompt)
	if err != nil {
		m.fail(err)
		return "", err
	}
	m.mu.Lock()
	hadErr := m.err != ""
	m.err = ""
	m.mu.Unlock()
	if hadErr {
		m.changed()
	}
	return text, nil
}

func (m *Manager) fail(err error) {
	m.mu.Lock()
	m.err = err.Error()
	m.mu.Unlock()
	m.changed()
}

// serve starts whisper-server with the model when it isn't up, and pushes
// its idle stop back.
func (m *Manager) serve(ctx context.Context, engine string, md Model) (int, error) {
	m.mu.Lock()
	s := m.srv
	m.mu.Unlock()
	if s != nil && s.model == md.Name {
		select {
		case <-s.done:
		default:
			s.idle.Reset(m.idle())
			return s.port, nil
		}
	}
	m.stopServer()
	m.StopStale()
	port, err := freePort()
	if err != nil {
		return 0, err
	}
	cmd := exec.Command(engine, "-m", m.modelPath(md), "--host", "127.0.0.1", "--port", strconv.Itoa(port))
	var logs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &logs, &logs
	if err := cmd.Start(); err != nil {
		return 0, fmt.Errorf("couldn't start whisper-server: %w", err)
	}
	_ = os.MkdirAll(m.Dir, 0o755)
	_ = os.WriteFile(m.pidFile(), []byte(strconv.Itoa(cmd.Process.Pid)), 0o644)
	s = &server{cmd: cmd, port: port, model: md.Name, done: make(chan struct{})}
	go func() { _ = cmd.Wait(); close(s.done) }()
	s.idle = time.AfterFunc(m.idle(), func() {
		m.run.Lock() // not in the middle of a transcription
		defer m.run.Unlock()
		m.mu.Lock()
		current := m.srv == s
		m.mu.Unlock()
		if current {
			m.stop(s)
		}
	})
	m.mu.Lock()
	m.srv = s
	m.mu.Unlock()
	// Loading the model takes a few seconds.
	deadline := time.Now().Add(2 * time.Minute)
	for {
		if r, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/", port)); err == nil {
			r.Body.Close()
			m.mu.Lock()
			s.ready = true
			m.mu.Unlock()
			m.changed()
			return port, nil
		}
		select {
		case <-s.done:
			return 0, fmt.Errorf("whisper-server stopped: %s", lastLine(logs.String()))
		case <-ctx.Done():
			m.stop(s)
			return 0, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			m.stop(s)
			return 0, errors.New("whisper-server didn't start in time")
		}
	}
}

func (m *Manager) stopServer() {
	m.mu.Lock()
	s := m.srv
	m.mu.Unlock()
	if s != nil {
		m.stop(s)
	}
}

func (m *Manager) stop(s *server) {
	m.mu.Lock()
	if m.srv == s {
		m.srv = nil
	}
	m.mu.Unlock()
	s.idle.Stop()
	_ = s.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-s.done:
	case <-time.After(3 * time.Second):
		_ = s.cmd.Process.Kill()
		<-s.done
	}
	_ = os.Remove(m.pidFile())
	m.changed()
}

func (m *Manager) idle() time.Duration {
	if m.Idle != nil {
		if d := m.Idle(); d > 0 {
			return d
		}
	}
	return IdleAfter
}

// restart stops whisper-server, once no transcription is running, and
// starts it with the chosen model.
func (m *Manager) restart() {
	m.run.Lock()
	m.stopServer()
	m.run.Unlock()
	m.Warm()
}

// Warm starts whisper-server with the chosen model in the background when
// voice is set up and it isn't running, so the first clip doesn't wait for
// the model to load. A running server's idle stop is pushed back.
func (m *Manager) Warm() {
	md, ok := modelNamed(m.chosen())
	engine := FindTool(m.Engine(), "whisper-server")
	if !ok || engine == "" || !m.installed(md) {
		return
	}
	go func() {
		m.run.Lock()
		defer m.run.Unlock()
		if _, err := m.serve(context.Background(), engine, md); err != nil {
			m.fail(err)
		}
	}()
}

// Close stops the server.
func (m *Manager) Close() { m.stopServer() }

// StopStale stops a whisper-server an earlier daemon left running.
func (m *Manager) StopStale() {
	b, err := os.ReadFile(m.pidFile())
	if err != nil {
		return
	}
	_ = os.Remove(m.pidFile())
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || pid <= 1 {
		return
	}
	m.mu.Lock()
	mine := m.srv != nil && m.srv.cmd.Process.Pid == pid
	m.mu.Unlock()
	if mine {
		return
	}
	out, err := exec.Command("ps", "-p", strconv.Itoa(pid), "-o", "comm=").Output()
	if err == nil && strings.Contains(string(out), "whisper") {
		_ = syscall.Kill(pid, syscall.SIGTERM)
	}
}

func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return lines[len(lines)-1]
}

// inference posts the audio to whisper-server's /inference.
func inference(ctx context.Context, port int, audio []byte, prompt string) (string, error) {
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	fw, _ := w.CreateFormFile("file", "audio.wav")
	_, _ = fw.Write(audio)
	_ = w.WriteField("response_format", "json")
	_ = w.WriteField("temperature", "0")
	if prompt != "" {
		_ = w.WriteField("prompt", prompt)
	}
	_ = w.Close()
	req, err := http.NewRequestWithContext(ctx, "POST", fmt.Sprintf("http://127.0.0.1:%d/inference", port), &body)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("whisper-server didn't answer: %w", err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var out struct {
		Text  string `json:"text"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(b, &out); err != nil || resp.StatusCode != http.StatusOK || out.Error != "" {
		msg := out.Error
		if msg == "" {
			msg = strings.TrimSpace(string(b))
		}
		return "", fmt.Errorf("whisper-server: %s %s", resp.Status, msg)
	}
	return strings.TrimSpace(out.Text), nil
}

// IsWAV16kMono says whether audio is 16-bit PCM WAV, 16 kHz, mono: what
// whisper-server takes as it is.
func IsWAV16kMono(b []byte) bool {
	if len(b) < 12 || string(b[0:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		return false
	}
	for i := 12; i+8 <= len(b); {
		id, size := string(b[i:i+4]), int(binary.LittleEndian.Uint32(b[i+4:i+8]))
		if id == "fmt " && i+8+16 <= len(b) {
			f := b[i+8:]
			return binary.LittleEndian.Uint16(f[0:2]) == 1 && binary.LittleEndian.Uint16(f[2:4]) == 1 &&
				binary.LittleEndian.Uint32(f[4:8]) == 16000 && binary.LittleEndian.Uint16(f[14:16]) == 16
		}
		i += 8 + size + size%2
	}
	return false
}

// convert makes 16 kHz mono WAV of other audio with ffmpeg.
func convert(ctx context.Context, audio []byte) ([]byte, error) {
	ff := FindTool("", "ffmpeg")
	if ff == "" {
		return nil, ErrBadAudio
	}
	cmd := exec.CommandContext(ctx, ff, "-nostdin", "-loglevel", "error", "-i", "pipe:0",
		"-ar", "16000", "-ac", "1", "-c:a", "pcm_s16le", "-f", "wav", "pipe:1")
	cmd.Stdin = bytes.NewReader(audio)
	var out, errs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errs
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("ffmpeg couldn't read the audio: %s", lastLine(errs.String()))
	}
	return out.Bytes(), nil
}

// Prompt is Whisper's initial prompt from words a work uses (its summary,
// repos, branches, area): each once, kept short.
func Prompt(words ...string) string {
	seen := map[string]bool{}
	var out []string
	n := 0
	for _, w := range words {
		w = strings.TrimSpace(w)
		if w == "" || seen[strings.ToLower(w)] {
			continue
		}
		if n+len(w) > 200 {
			break
		}
		seen[strings.ToLower(w)] = true
		out = append(out, w)
		n += len(w) + 2
	}
	return strings.Join(out, ", ")
}
