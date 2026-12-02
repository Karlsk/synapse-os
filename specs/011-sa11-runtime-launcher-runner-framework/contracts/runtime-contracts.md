# Frozen Contracts: SA-11 Runtime Launcher & Runner Framework

Verbatim alignment with `docs/SuperAgent-Go/DDD/L1/spec_11_runtime_launcher_runner_framework.md` §4.

## 1. Package `internal/runtime/launcher`

```go
package launcher

const (
	ModeLocal              = "local"
	DefaultScannerInitBuf  = 64 * 1024
	DefaultScannerMaxLine  = 16 * 1024 * 1024
	DefaultStderrTailBytes = 2048
)

type PathResolver interface {
	Find(cli string) (string, bool)
	BuildEnv(base []string, extra map[string]string, strip []string) []string
}

type LocalLauncher struct { /* resolver PathResolver */ }

func NewLocalLauncher(resolver PathResolver) *LocalLauncher
func (l *LocalLauncher) Mode() string
func (l *LocalLauncher) Start(ctx context.Context, spec spi.ProcessSpec) (spi.ProcessHandle, error)

func NewLineScanner(r io.Reader, maxLineBytes int) *bufio.Scanner

type RollingTail struct { /* mu sync.Mutex; buf []byte; limit int */ }

func NewRollingTail(limit int) *RollingTail
func (t *RollingTail) AppendLine(line string)
func (t *RollingTail) String() string

type DrainOptions struct {
	SessionID     string
	CLIName       string
	IgnoreSubstrs []string
	Logger        *slog.Logger
}

func DrainStderr(ctx context.Context, r io.Reader, tail *RollingTail, opts DrainOptions)
```

## 2. Package `internal/runtime/runner`

```go
package runner

// 1. Registry
type Registry struct { /* mu sync.RWMutex; runners map[model.AgentType]spi.AgentRunner; order []model.AgentType */ }

func NewRegistry() *Registry
func (r *Registry) Register(runner spi.AgentRunner) error
func (r *Registry) Get(t model.AgentType) (spi.AgentRunner, bool)
func (r *Registry) Capabilities() []spi.RunnerCapabilities

// 2. JSONLineRunner
type JSONLineAdapter interface {
	Type() model.AgentType
	Capabilities() spi.RunnerCapabilities
	Command() string
	Timeout() time.Duration
	Precondition(req model.AgentRunRequest) error
	BuildProcessSpec(req model.AgentRunRequest, resumeID string) (spec spi.ProcessSpec, stdinPayload []byte, err error)
	NewParser() spi.StreamParser
}

type LoggedTokensHook interface {
	BeforeRun(req model.AgentRunRequest) any
	LoggedTokens(req model.AgentRunRequest, before any) []model.TokenUsage
}

type JSONLineRunner struct { /* adapter JSONLineAdapter; launcher spi.ProcessLauncher */ }

func NewJSONLineRunner(adapter JSONLineAdapter, l spi.ProcessLauncher) *JSONLineRunner
func (r *JSONLineRunner) Type() model.AgentType
func (r *JSONLineRunner) Capabilities() spi.RunnerCapabilities
func (r *JSONLineRunner) Run(ctx context.Context, req model.AgentRunRequest, sink spi.EventSink) error
func (r *JSONLineRunner) RunChat(ctx context.Context, req model.AgentRunRequest, sink spi.EventSink) error

func CanWrite(req model.AgentRunRequest) bool
func BuildPromptWithMemory(req model.AgentRunRequest, resumeID string) string
func ModelOrDefault(model string) string

// 3. Tokens & Events
func NewEvent(sessionID string, seq int64, evType model.AgentEventType, payload string) model.AgentEvent
func EmitTokens(sink spi.EventSink, sessionID string, seq int64, usage []model.TokenUsage)
func ParseTokens(rawJSON string) ([]model.TokenUsage, error)
func FromTotalInput(model string, totalInput, cacheRead, cacheWrite, output, reasoning int64) model.TokenUsage
func WithModel(usage []model.TokenUsage, fallbackModel string) []model.TokenUsage

// 4. CliPaths
type NetworkOptions struct {
	HTTPProxy     string
	HTTPSProxy    string
	NoProxy       string
	CABundleFile  string
	NPMRegistry   string
	ExtraChildEnv map[string]string
}

type CliPaths struct { /* nodeRoot string; net NetworkOptions */ }

func NewCliPaths(nodeDir string, net NetworkOptions) *CliPaths
func NewCliPathsFromRuntime(nodeDir string, netRT *config.NetworkRuntime) *CliPaths
func (c *CliPaths) NodeRoot() string
func (c *CliPaths) PrivateNodeBin() string
func (c *CliPaths) SearchPath() []string
func (c *CliPaths) Find(cli string) (string, bool)
func (c *CliPaths) BuildEnv(base []string, extra map[string]string, strip []string) []string

// 5. ImageAttachmentStore
const (
	MaxImages       = 5
	MaxImageBytes   = 5 * 1024 * 1024
	ImageOnlyPrompt = "See the attached image(s)."
)

type StoredImage struct {
	Bytes     []byte
	MediaType string
}

type ImageAttachmentStore struct { /* root string */ }

func NewImageAttachmentStore(dir string) *ImageAttachmentStore
func (s *ImageAttachmentStore) Save(ctx context.Context, ownerID, messageID string, uploads []model.ImageUpload) ([]model.ImageAttachment, error)
func (s *ImageAttachmentStore) List(ctx context.Context, ownerID, messageID string) ([]model.ImageAttachment, error)
func (s *ImageAttachmentStore) Read(ctx context.Context, ownerID, messageID string, index int) (*StoredImage, error)
func (s *ImageAttachmentStore) URLs(ctx context.Context, basePath, ownerID, messageID string) ([]string, error)
func (s *ImageAttachmentStore) DeleteMessage(ctx context.Context, ownerID, messageID string) error
func (s *ImageAttachmentStore) CleanupTempFiles(ctx context.Context, maxAge time.Duration) (int, error)
func SniffImage(b []byte) (mediaType string, ok bool)
func ImageExtension(mediaType string) string
```

## 3. Exact Error Messages (`spec_11` §4.3)

| Scenario | Error Type / Event | Exact Message |
|---|---|---|
| `LocalLauncher.Start` with canceled `ctx` | `ctx.Err()` | Standard context error; no files created, no process started |
| `Registry.Register` nil / empty type / duplicate | `apperror.InvalidArg` / `apperror.Conflict` | Rejects nil/empty and refuses overwrite |
| `JSONLineRunner` missing credential | `model.EventError` | `"还没有配置 <cliName> 的 API Key：请到 Models 页的 API Key 里添加"` |
| `JSONLineRunner` line > 16 MiB | `model.EventError` + kill process group | `"<cmd> output line exceeded 16 MiB buffer limit"` |
| `JSONLineRunner` timeout | `model.EventError` + kill process group | `"<cmd> timed out after <N>s"` |
| `JSONLineRunner` non-zero exit (unconcluded, not canceled) | `model.EventError` | `"<cmd> exited with code <code>[: <tail>]"` |
| `ImageAttachmentStore.Save` > 5 images | `apperror.InvalidArg` | `"At most 5 images per message"` |
| `ImageAttachmentStore.Save` invalid base64 | `apperror.InvalidArg` | `"Image is not valid base64"` |
| `ImageAttachmentStore.Save` > 5 MiB | `apperror.InvalidArg` | `"Image exceeds 5 MB"` |
| `ImageAttachmentStore.Save` unsupported magic | `apperror.InvalidArg` | `"Only PNG, JPEG, GIF and WebP images are supported"` |
| `ImageAttachmentStore.Save` / `DeleteMessage` invalid UUID | `apperror.InvalidArg` | `"Invalid id"` |
| `ImageAttachmentStore.Read` out of range / invalid UUID / cross-tenant | `apperror.NotFound` | `"No image <index> on message <messageId>"` |
