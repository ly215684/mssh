// Package model 定义主进程与渲染进程共享的数据结构。
// 字段与 src/shared/types.ts 一一对应（JSON 均为小驼峰），改动需两侧同步。
package model

// 认证方式
const (
	AuthPassword = "password"
	AuthKey      = "key"
)

// 连接协议
const (
	ProtocolSSH    = "ssh"
	ProtocolTelnet = "telnet"
	ProtocolVNC    = "vnc"
)

// Connection 是服务器连接配置。
type Connection struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Protocol string `json:"protocol,omitempty"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Username string `json:"username"`
	AuthType string `json:"authType"`
	// Password 密码（落盘时加密，渲染进程拿到的是明文）
	Password string `json:"password"`
	// PrivateKey 私钥内容（OpenSSH/PEM 文本）
	PrivateKey string `json:"privateKey"`
	// PrivateKeyPath 旧版配置遗留的私钥文件路径（仅为兼容已保存的连接）
	PrivateKeyPath string `json:"privateKeyPath,omitempty"`
	// KeyPassphrase 私钥口令
	KeyPassphrase string `json:"keyPassphrase"`
	// X11Forwarding 启用 X11 转发
	X11Forwarding bool `json:"x11Forwarding,omitempty"`
	// GroupID 所属分组 id
	GroupID    *string `json:"groupId,omitempty"`
	CreatedAt  int64   `json:"createdAt"`
	LastUsedAt int64   `json:"lastUsedAt,omitempty"`
}

// ConnGroup 是连接分组。
type ConnGroup struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Collapsed bool   `json:"collapsed,omitempty"`
}

// TerminalHighlightSettings 是终端关键词高亮设置。
type TerminalHighlightSettings struct {
	Enabled  bool     `json:"enabled"`
	Palette  []string `json:"palette"`
	Keywords []string `json:"keywords"`
}

// TerminalSettings 是终端设置。
type TerminalSettings struct {
	FontFamily      string                    `json:"fontFamily"`
	FontSize        int                       `json:"fontSize"`
	CursorStyle     string                    `json:"cursorStyle"`
	CursorBlink     bool                      `json:"cursorBlink"`
	Scrollback      int                       `json:"scrollback"`
	BellStyle       string                    `json:"bellStyle"`
	EditorMaxSizeMB int                       `json:"editorMaxSizeMB"`
	Highlight       TerminalHighlightSettings `json:"highlight"`
}

// SshSettings 是 SSH 连接设置。
type SshSettings struct {
	KeepaliveInterval      int    `json:"keepaliveInterval"`
	ConnectTimeout         int    `json:"connectTimeout"`
	Compression            bool   `json:"compression"`
	AutoReconnect          bool   `json:"autoReconnect"`
	TransferConcurrency    int    `json:"transferConcurrency"`
	TransferSpeedLimitKBps int    `json:"transferSpeedLimitKBps"`
	X11Display             string `json:"x11Display"`
}

// AiSettings 是大模型设置（apiKey 落盘时加密）。
type AiSettings struct {
	Provider     string `json:"provider"`
	APIKey       string `json:"apiKey"`
	BaseURL      string `json:"baseUrl"`
	Model        string `json:"model"`
	SystemPrompt string `json:"systemPrompt"`
	Mode         string `json:"mode"`
	ApprovalMode string `json:"approvalMode"`
}

// ChatToolCall 是模型返回的工具调用。
type ChatToolCall struct {
	ID       string           `json:"id"`
	Type     string           `json:"type"`
	Function ChatToolFunction `json:"function"`
}

// ChatToolFunction 是工具调用的函数部分。
type ChatToolFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// ChatMessage 是发送给 OpenAI 兼容接口的对话消息。
type ChatMessage struct {
	Role string `json:"role"`
	// Content assistant 仅调用工具时可能为 null
	Content *string `json:"content"`
	// ToolCalls 保持 OpenAI 的蛇形命名
	ToolCalls  []ChatToolCall `json:"tool_calls,omitempty"`
	ToolCallID string         `json:"tool_call_id,omitempty"`
}

// AiAgentContext 是代理模式执行上下文。
type AiAgentContext struct {
	SessionID      string `json:"sessionId"`
	Host           string `json:"host"`
	Username       string `json:"username"`
	ConnectionName string `json:"connectionName,omitempty"`
}

// AiStartPayload 是发起一次 AI 请求的载荷。
type AiStartPayload struct {
	Messages []ChatMessage   `json:"messages"`
	Mode     string          `json:"mode"`
	Context  *AiAgentContext `json:"context,omitempty"`
}

// AiToolCall 是一次 MCP 工具调用。
type AiToolCall struct {
	ID            string         `json:"id"`
	Name          string         `json:"name"`
	Args          map[string]any `json:"args"`
	NeedsApproval bool           `json:"needsApproval"`
	Status        string         `json:"status"`
	Output        string         `json:"output,omitempty"`
}

// AiTestResult 是 AI 连通性测试结果。
type AiTestResult struct {
	OK    bool   `json:"ok"`
	Reply string `json:"reply,omitempty"`
	Error string `json:"error,omitempty"`
	Code  string `json:"code,omitempty"`
}

// WebDavSettings 是 WebDAV 云同步配置。
type WebDavSettings struct {
	URL       string `json:"url"`
	Username  string `json:"username"`
	Password  string `json:"password"`
	RemoteDir string `json:"remoteDir"`
	FileName  string `json:"fileName"`
}

// SyncSettings 是配置同步设置。
type SyncSettings struct {
	Password string         `json:"password"`
	WebDav   WebDavSettings `json:"webdav"`
}

// ToolbarItemState 是终端工具栏按钮状态。
type ToolbarItemState struct {
	ID      string `json:"id"`
	Enabled bool   `json:"enabled"`
}

// ToolbarSettings 是终端工具栏设置（items 顺序即渲染顺序）。
type ToolbarSettings struct {
	Items []ToolbarItemState `json:"items"`
}

// AppSettings 是应用设置。
type AppSettings struct {
	Language       string           `json:"language"`
	Theme          string           `json:"theme"`
	RestoreSession bool             `json:"restoreSession"`
	AutoUpdate     bool             `json:"autoUpdate"`
	Terminal       TerminalSettings `json:"terminal"`
	Toolbar        ToolbarSettings  `json:"toolbar"`
	SSH            SshSettings      `json:"ssh"`
	AI             AiSettings       `json:"ai"`
	Sync           SyncSettings     `json:"sync"`
}

// SyncData 是同步载荷（加密前的内容）。
type SyncData struct {
	Scope       string       `json:"scope,omitempty"`
	Settings    *AppSettings `json:"settings,omitempty"`
	Connections []Connection `json:"connections"`
	Groups      []ConnGroup  `json:"groups"`
	Layout      *LayoutState `json:"layout,omitempty"`
}

// SyncEnvelope 是同步信封（写入文件 / 上传 WebDAV 的加密结构）。
type SyncEnvelope struct {
	Format     string `json:"format"`
	Version    int    `json:"version"`
	Alg        string `json:"alg"`
	KDF        string `json:"kdf"`
	Iterations int    `json:"iterations"`
	Salt       string `json:"salt"`
	IV         string `json:"iv"`
	Tag        string `json:"tag"`
	Data       string `json:"data"`
	CreatedAt  int64  `json:"createdAt"`
}

// SyncFileResult 是导出到文件的结果。
type SyncFileResult struct {
	Canceled    bool   `json:"canceled"`
	Path        string `json:"path,omitempty"`
	Connections int    `json:"connections"`
	Groups      int    `json:"groups"`
}

// SyncUploadResult 是 WebDAV 上传结果。
type SyncUploadResult struct {
	Connections int   `json:"connections"`
	Groups      int   `json:"groups"`
	Bytes       int64 `json:"bytes"`
}

// WebDavTestResult 是 WebDAV 连通性测试结果。
type WebDavTestResult struct {
	OK      bool   `json:"ok"`
	Message string `json:"message"`
	Status  int    `json:"status,omitempty"`
}

// SessionTab 是会话标签。
type SessionTab struct {
	ID           string `json:"id"`
	ConnectionID string `json:"connectionId"`
	Type         string `json:"type"`
	Title        string `json:"title"`
}

// LayoutState 是布局持久化（会话恢复）。
type LayoutState struct {
	Tabs        []SessionTab `json:"tabs"`
	ActiveTabID *string      `json:"activeTabId"`
}

// FileInfo 是文件条目（本地/远程通用）。
type FileInfo struct {
	Name    string  `json:"name"`
	Path    string  `json:"path"`
	IsDir   bool    `json:"isDir"`
	Size    int64   `json:"size"`
	Mtime   int64   `json:"mtime"`
	Mode    *uint32 `json:"mode,omitempty"`
	Symlink bool    `json:"symlink,omitempty"`
}

// EditHistoryEntry 是远程文件的历史版本。
type EditHistoryEntry struct {
	ID      string `json:"id"`
	SavedAt int64  `json:"savedAt"`
	Size    int64  `json:"size"`
}

// SshSessionInfo 是连接成功后回传的会话信息。
type SshSessionInfo struct {
	SessionID string `json:"sessionId"`
	Cipher    string `json:"cipher"`
	Kex       string `json:"kex"`
	Host      string `json:"host"`
	Port      int    `json:"port"`
	Username  string `json:"username"`
	WSURL     string `json:"wsUrl,omitempty"`
}

// SysStats 是远程服务器实时资源占用。
type SysStats struct {
	CPU       float64 `json:"cpu"`
	Mem       float64 `json:"mem"`
	MemUsed   float64 `json:"memUsed"`
	MemTotal  float64 `json:"memTotal"`
	Disk      float64 `json:"disk"`
	DiskUsed  float64 `json:"diskUsed"`
	DiskTotal float64 `json:"diskTotal"`
}

// ExecResult 是 SSH 一次性命令执行结果。
type ExecResult struct {
	Code   int    `json:"code"`
	Stdout string `json:"stdout"`
	Stderr string `json:"stderr"`
}

// TransferItem 是传输任务。
type TransferItem struct {
	ID           string  `json:"id"`
	Direction    string  `json:"direction"`
	ConnectionID string  `json:"connectionId"`
	LocalPath    string  `json:"localPath"`
	RemotePath   string  `json:"remotePath"`
	Name         string  `json:"name"`
	Size         int64   `json:"size"`
	Transferred  int64   `json:"transferred"`
	Status       string  `json:"status"`
	Speed        float64 `json:"speed"`
	Error        string  `json:"error,omitempty"`
}

// UpdateEvent 是自动更新事件。
type UpdateEvent struct {
	Type    string         `json:"type"`
	Payload *UpdatePayload `json:"payload,omitempty"`
}

// UpdatePayload 是自动更新事件的载荷。
type UpdatePayload struct {
	Version        string  `json:"version,omitempty"`
	Percent        float64 `json:"percent,omitempty"`
	Transferred    int64   `json:"transferred,omitempty"`
	Total          int64   `json:"total,omitempty"`
	BytesPerSecond float64 `json:"bytesPerSecond,omitempty"`
	Message        string  `json:"message,omitempty"`
}

// AllConfig 是一次性返回的完整配置。
type AllConfig struct {
	Settings    AppSettings  `json:"settings"`
	Connections []Connection `json:"connections"`
	Groups      []ConnGroup  `json:"groups"`
	Layout      *LayoutState `json:"layout"`
	DataDir     string       `json:"dataDir"`
}

// PickedPrivateKey 是通过系统对话框选中的私钥文件。
type PickedPrivateKey struct {
	Path    string `json:"path"`
	Name    string `json:"name"`
	Content string `json:"content"`
}

// ConflictRequest 是 SFTP 同名冲突询问。
type ConflictRequest struct {
	Token        string `json:"token"`
	Target       string `json:"target"`
	Name         string `json:"name"`
	Dir          string `json:"dir"`
	ShowCheckbox bool   `json:"showCheckbox"`
}

// ConflictResult 是渲染进程对冲突询问的回复（Cancel 表示放弃整批传输）。
type ConflictResult struct {
	Action   string `json:"action"`
	ApplyAll bool   `json:"applyAll"`
	Cancel   bool   `json:"cancel,omitempty"`
}
