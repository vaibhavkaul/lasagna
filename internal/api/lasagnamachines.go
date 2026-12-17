package api

// Cloud Lasagna machines: a box at a provider (or any host in
// ~/.ssh/config) that runs agents, not only builds. See
// docs/cloud-machines.md for the endpoints.

// Roles of a box Lasagna keeps a record of.
const (
	RoleBuild   = "build"
	RoleMachine = "machine"
)

// The stages a box goes through to become a Lasagna machine, in order.
// Each is safe to run again.
const (
	StageInstall = "install"
	StageConnect = "connect"
	StageSignIn  = "signin"
	StageRepos   = "repos"
	StageClaude  = "claude"
	StageCheck   = "check"
)

// MachineStages is the stages in order.
var MachineStages = []string{StageInstall, StageConnect, StageSignIn, StageRepos, StageClaude, StageCheck}

// Stage states.
const (
	StagePending = "pending"
	StageRunning = "running"
	// StageWaiting is a stage that needs the person: a sign-in to approve,
	// repos or Claude setup to choose.
	StageWaiting = "waiting"
	StageDone    = "done"
	StageFailed  = "failed"
)

// MachineStage is one stage's progress.
type MachineStage struct {
	Name  string `json:"name"`
	State string `json:"state"`
	// Step is what it's doing now ("3/8 installing Claude Code"); Detail
	// what it found once done ("tmux 3.5a, claude 2.1.348").
	Step   string `json:"step,omitempty"`
	Detail string `json:"detail,omitempty"`
	Error  string `json:"error,omitempty"`
	// LogTail is the end of the stage's output when it failed.
	LogTail string `json:"log_tail,omitempty"`
	Started int64  `json:"started,omitempty"`
	Ended   int64  `json:"ended,omitempty"`
}

// Transports from a machine back to its main.
const (
	// TransportForward is ssh -R on hosts whose sshd allows it.
	TransportForward = "ssh-forward"
	// TransportRelay is `lasagna relay` over the ssh session's stdin and
	// stdout (Daytona's gateway refuses -R).
	TransportRelay = "relay"
)

// MachineSetup is a Lasagna machine's own state: GET
// /machines/cloud/{provider}/{id}/machine.
type MachineSetup struct {
	Provider string         `json:"provider"`
	ID       string         `json:"id"`
	Name     string         `json:"name"`
	Stages   []MachineStage `json:"stages"`
	// Node is the name it joined this machine as, and Connected whether
	// its daemon's connection is up now.
	Node      string `json:"node,omitempty"`
	Connected bool   `json:"connected"`
	// Transport is TransportForward or TransportRelay; TransportUp says
	// the tunnel or relay runs, and TransportError why it last dropped.
	Transport      string `json:"transport,omitempty"`
	TransportUp    bool   `json:"transport_up"`
	TransportError string `json:"transport_error,omitempty"`
	// Systemd says a unit keeps the box's daemon running; without one the
	// Mac starts it after every wake.
	Systemd bool `json:"systemd,omitempty"`
	// SleepMinutes is how long after its last work goes idle the Mac lets
	// it sleep (0: never, for an SSH host Lasagna can't stop). Asleep says
	// it's stopped now; CanSleep whether its provider can stop and start
	// it.
	SleepMinutes int  `json:"sleep_minutes"`
	CanSleep     bool `json:"can_sleep"`
	Asleep       bool `json:"asleep"`
	// LastBusy is when a work on it was last running or waiting on the
	// person (Unix seconds).
	LastBusy int64 `json:"last_busy,omitempty"`
	// SignIn is the sign-ins as last seen.
	SignIn MachineSignIns `json:"signin"`
	// Repos is the repos cloned there; Claude the Claude setup items
	// copied.
	Repos  []string `json:"repos,omitempty"`
	Claude []string `json:"claude,omitempty"`
	// Checks are the setup checks' results from the Check stage.
	Checks []MachineCheck `json:"checks,omitempty"`
}

// MakeMachine is POST /machines/lasagna: make a box a Lasagna machine.
// Exactly one of ID (a box or sandbox in the provider's account: a
// Lasagna build box, or another one, which is adopted), Alias (provider
// "ssh": a host from ~/.ssh/config) or New (a new box) is set.
type MakeMachine struct {
	Provider string      `json:"provider"`
	ID       string      `json:"id,omitempty"`
	Alias    string      `json:"alias,omitempty"`
	New      *NewMachine `json:"new,omitempty"`
	// HostKey is the SSH host's public key ("type base64") the person
	// confirmed from POST /machines/ssh-hosts/hostkey. Lasagna pins it and
	// requires it on every connection. A host Lasagna already pins a key
	// for may leave it empty to keep that key.
	HostKey string `json:"host_key,omitempty"`
	// SleepMinutes is how long after its last work goes idle it sleeps; 0
	// is the default (30).
	SleepMinutes int `json:"sleep_minutes,omitempty"`
}

// DefaultSleepMinutes is how long a machine stays up once its works are
// idle, unless set.
const DefaultSleepMinutes = 30

// AdoptableBox is GET /machines/adoptable: a box in a provider's account
// that can become a Lasagna machine: a Lasagna build box, or a sandbox
// made elsewhere (Lasagna adds its labels when adopting).
type AdoptableBox struct {
	Provider  string `json:"provider"`
	ID        string `json:"id"`
	Name      string `json:"name"`
	State     string `json:"state"`
	VCPU      int    `json:"vcpu"`
	MemoryGiB int    `json:"memory_gib"`
	DiskGiB   int    `json:"disk_gib"`
	// Lasagna says Lasagna made it (a build box); Role is its role then.
	Lasagna bool   `json:"lasagna"`
	Role    string `json:"role,omitempty"`
	// Ephemeral boxes lose their disk on a stop: they can't be adopted.
	Ephemeral    bool    `json:"ephemeral,omitempty"`
	PricePerHour float64 `json:"price_per_hour"`
}

// SSHHostOption is GET /machines/ssh-hosts: a host alias in ~/.ssh/config,
// as `ssh -G` resolves it, and whether it's a Lasagna machine already.
type SSHHostOption struct {
	Alias string `json:"alias"`
	Host  string `json:"host"`
	User  string `json:"user,omitempty"`
	Port  int    `json:"port"`
	// Proxy says it's reached through a ProxyCommand or ProxyJump.
	Proxy bool `json:"proxy,omitempty"`
	Added bool `json:"added,omitempty"`
	// Reachable says its ssh port answered just now; nil when it wasn't
	// tried (a host behind a proxy).
	Reachable *bool `json:"reachable,omitempty"`
}

// SSHHostKeyRequest is POST /machines/ssh-hosts/hostkey: fetch an SSH
// host's key for the person to confirm before it's added.
type SSHHostKeyRequest struct {
	Alias string `json:"alias"`
}

// SSHHostKey is its answer: the key the host showed just now, its SHA256
// fingerprint (as `ssh-keygen -lf` shows it), and how it compares with the
// key Lasagna already pins for the host: Pinned when it's the same one,
// Changed when Lasagna pins a different one.
type SSHHostKey struct {
	Alias       string `json:"alias"`
	Key         string `json:"key"`
	Type        string `json:"type"`
	Fingerprint string `json:"fingerprint"`
	Pinned      bool   `json:"pinned,omitempty"`
	Changed     bool   `json:"changed,omitempty"`
}

// Sign-in states.
const (
	SignInNone    = "signed-out"
	SignInStarted = "waiting"
	SignInDone    = "signed-in"
	SignInFailed  = "failed"
)

// MachineSignIns is GET /machines/cloud/{provider}/{id}/machine/signin.
type MachineSignIns struct {
	GitHub SignIn `json:"github"`
	Claude SignIn `json:"claude"`
}

// SignIn is one sign-in on a machine. While waiting, GitHub's has the
// device Code to enter at URL; Claude's has the URL to open, and the code
// it shows is sent back with POST .../signin/claude/code. Secrets are never
// part of it.
type SignIn struct {
	State string `json:"state"`
	Code  string `json:"code,omitempty"`
	URL   string `json:"url,omitempty"`
	// Account is who it's signed in as, when the tool says.
	Account string `json:"account,omitempty"`
	// Via is "device", "web" or "token".
	Via   string `json:"via,omitempty"`
	Error string `json:"error,omitempty"`
}

// StartSignIn is POST .../machine/signin/github and .../signin/claude.
// Empty starts the device-code or sign-in-link flow. Token signs in with a
// token instead: a GitHub token (gh auth login --with-token), or for Claude
// a CLAUDE_CODE_OAUTH_TOKEN, or an ANTHROPIC_API_KEY when TokenKind is
// "api_key". It is written to the box only, never logged or returned.
type StartSignIn struct {
	Token     string `json:"token,omitempty"`
	TokenKind string `json:"token_kind,omitempty"`
}

// SignInCode is POST .../machine/signin/claude/code: the code Claude's
// sign-in page showed.
type SignInCode struct {
	Code string `json:"code"`
}

// RepoOption is GET /machines/repo-options: a repo in this Mac's work dir
// that can be cloned on a machine, with the secrets it could take along.
type RepoOption struct {
	Name   string `json:"name"`
	Origin string `json:"origin,omitempty"`
	// GitCrypt says it uses git-crypt; Unlocked whether it is unlocked
	// here (its key can be copied only then).
	GitCrypt bool `json:"git_crypt,omitempty"`
	Unlocked bool `json:"unlocked,omitempty"`
	// EnvFiles are the .env files at its top, never ticked by default.
	EnvFiles []string `json:"env_files,omitempty"`
}

// MachineRepos is POST .../machine/repos: the repos to clone, each with
// the secrets chosen for it. An empty list finishes the stage with none.
type MachineRepos struct {
	Repos []MachineRepo `json:"repos"`
}

// MachineRepo is one repo to clone on a machine.
type MachineRepo struct {
	Name string `json:"name"`
	// GitCryptKey copies the repo's git-crypt key and unlocks it there.
	GitCryptKey bool `json:"git_crypt_key,omitempty"`
	// EnvFiles are the .env files to copy, by name.
	EnvFiles []string `json:"env_files,omitempty"`
}

// Kinds of Claude setup item.
const (
	ClaudeMD          = "claude-md"
	ClaudeSkill       = "skill"
	ClaudeAgent       = "agent"
	ClaudeCommand     = "command"
	ClaudePlugin      = "plugin"
	ClaudePermissions = "permissions"
	ClaudeMCP         = "mcp"
	ClaudeHook        = "hook"
)

// ClaudeItem is one thing in ~/.claude on this Mac that a machine can get.
// Default says it's ticked to begin with: never when it has a secret or
// points at a path on this Mac.
type ClaudeItem struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Detail string `json:"detail,omitempty"`
	// HasSecret says it carries a secret (an MCP server's env or headers);
	// MacPath that it runs or names a path on this Mac.
	HasSecret bool `json:"has_secret,omitempty"`
	MacPath   bool `json:"mac_path,omitempty"`
	Default   bool `json:"default"`
	// Size is the bytes copied, for files.
	Size int64 `json:"size,omitempty"`
}

// ClaudeInventory is GET /machines/claude-setup.
type ClaudeInventory struct {
	Items []ClaudeItem `json:"items"`
}

// CopyClaude is POST .../machine/claude-setup: the item ids to copy. An
// empty list finishes the stage with nothing copied.
type CopyClaude struct {
	Items []string `json:"items"`
}

// MachineCheck is one setup check run on the machine. Optional ones (Jira,
// Mutagen) don't hold it back.
type MachineCheck struct {
	Name     string `json:"name"`
	OK       bool   `json:"ok"`
	Optional bool   `json:"optional,omitempty"`
	Detail   string `json:"detail,omitempty"`
	Fix      string `json:"fix,omitempty"`
}

// FixCheck is POST .../machine/check/fix: run a failed check's fix there.
type FixCheck struct {
	Name string `json:"name"`
}

// SetSleep is PUT .../machine/sleep.
type SetSleep struct {
	SleepMinutes int `json:"sleep_minutes"`
}
