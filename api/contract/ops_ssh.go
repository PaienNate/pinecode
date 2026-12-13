package contract

import (
	"net/http"

	"github.com/danielgtaylor/huma/v2"
)

// RegisterSSH mounts the SSH workspace (folders, hosts, shells, SFTP, metrics)
// contract operations.
func RegisterSSH(api huma.API, h Handler) {
	huma.Register(api, SSHFolderListOp, wrap[SSHFolderListRequest, SSHFolderListResponse]("ssh.folder.list", h))
	huma.Register(api, SSHFolderCreateOp, wrap[SSHFolderCreateRequest, SSHFolderCreateResponse]("ssh.folder.create", h))
	huma.Register(api, SSHFolderUpdateOp, wrap[SSHFolderUpdateRequest, SSHFolderUpdateResponse]("ssh.folder.update", h))
	huma.Register(api, SSHFolderDeleteOp, wrap[SSHFolderDeleteRequest, SSHFolderDeleteResponse]("ssh.folder.delete", h))

	huma.Register(api, SSHHostListOp, wrap[SSHHostListRequest, SSHHostListResponse]("ssh.host.list", h))
	huma.Register(api, SSHHostCreateOp, wrap[SSHHostCreateRequest, SSHHostCreateResponse]("ssh.host.create", h))
	huma.Register(api, SSHHostUpdateOp, wrap[SSHHostUpdateRequest, SSHHostUpdateResponse]("ssh.host.update", h))
	huma.Register(api, SSHHostDeleteOp, wrap[SSHHostDeleteRequest, SSHHostDeleteResponse]("ssh.host.delete", h))
	huma.Register(api, SSHHostTestOp, wrap[SSHHostTestRequest, SSHHostTestResponse]("ssh.host.test", h))
	huma.Register(api, SSHHostImportConfigOp, wrap[SSHHostImportConfigRequest, SSHHostImportConfigResponse]("ssh.host.importConfig", h))
	huma.Register(api, SSHHostMetricsOp, wrap[SSHHostMetricsRequest, SSHHostMetricsResponse]("ssh.host.metrics", h))

	huma.Register(api, SSHShellListOp, wrap[SSHShellListRequest, SSHShellListResponse]("ssh.shell.list", h))
	huma.Register(api, SSHShellCreateOp, wrap[SSHShellCreateRequest, SSHShellCreateResponse]("ssh.shell.create", h))
	huma.Register(api, SSHShellDeleteOp, wrap[SSHShellDeleteRequest, SSHShellDeleteResponse]("ssh.shell.delete", h))

	huma.Register(api, SSHSFTPListOp, wrap[SSHSFTPListRequest, SSHSFTPListResponse]("ssh.sftp.list", h))
	huma.Register(api, SSHSFTPMkdirOp, wrap[SSHSFTPMkdirRequest, SSHSFTPMkdirResponse]("ssh.sftp.mkdir", h))
	huma.Register(api, SSHSFTPRenameOp, wrap[SSHSFTPRenameRequest, SSHSFTPRenameResponse]("ssh.sftp.rename", h))
	huma.Register(api, SSHSFTPDeleteOp, wrap[SSHSFTPDeleteRequest, SSHSFTPDeleteResponse]("ssh.sftp.delete", h))
	huma.Register(api, SSHSFTPReadOp, wrap[SSHSFTPReadRequest, SSHSFTPReadResponse]("ssh.sftp.read", h))
	huma.Register(api, SSHSFTPWriteOp, wrap[SSHSFTPWriteRequest, SSHSFTPWriteResponse]("ssh.sftp.write", h))
}

// --- Shared wire types ---

type SSHFolder struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	ParentID  string  `json:"parentId"`
	SortOrder int     `json:"sortOrder"`
	CreatedAt float64 `json:"createdAt"`
	UpdatedAt float64 `json:"updatedAt"`
}

type SSHHost struct {
	ID              string  `json:"id"`
	FolderID        string  `json:"folderId"`
	Name            string  `json:"name"`
	Host            string  `json:"host"`
	Port            int     `json:"port"`
	Username        string  `json:"username"`
	AuthType        string  `enum:"password,key"                          json:"authType"`
	HasPassword     bool    `json:"hasPassword"`
	HasPrivateKey   bool    `json:"hasPrivateKey"`
	HasPassphrase   bool    `json:"hasPassphrase"`
	ProxyType       string  `enum:"none,socks5,http,jump"                 json:"proxyType"`
	ProxyHost       string  `json:"proxyHost"`
	ProxyPort       int     `json:"proxyPort"`
	ProxyUser       string  `json:"proxyUser"`
	HasProxyPass    bool    `json:"hasProxyPass"`
	JumpHostID      string  `json:"jumpHostId"`
	Note            string  `json:"note"`
	AIPolicy        string  `enum:"readonly,ask-write,allow-all,deny"     json:"aiPolicy"`
	HostFingerprint string  `json:"hostFingerprint"`
	LastConnectedAt float64 `json:"lastConnectedAt"`
	CreatedAt       float64 `json:"createdAt"`
	UpdatedAt       float64 `json:"updatedAt"`
	Connected       bool    `json:"connected"`
}

type SSHHostUpsertBody struct {
	FolderID        string `json:"folderId,omitempty"`
	Name            string `json:"name,omitempty"`
	Host            string `json:"host"`
	Port            int    `json:"port,omitempty"`
	Username        string `json:"username,omitempty"`
	AuthType        string `enum:"password,key"                      json:"authType,omitempty"`
	Password        string `json:"password,omitempty"`
	ClearPassword   bool   `json:"clearPassword,omitempty"`
	PrivateKey      string `json:"privateKey,omitempty"`
	ClearPrivateKey bool   `json:"clearPrivateKey,omitempty"`
	Passphrase      string `json:"passphrase,omitempty"`
	ClearPassphrase bool   `json:"clearPassphrase,omitempty"`
	ProxyType       string `enum:"none,socks5,http,jump"             json:"proxyType,omitempty"`
	ProxyHost       string `json:"proxyHost,omitempty"`
	ProxyPort       int    `json:"proxyPort,omitempty"`
	ProxyUser       string `json:"proxyUser,omitempty"`
	ProxyPass       string `json:"proxyPass,omitempty"`
	ClearProxyPass  bool   `json:"clearProxyPass,omitempty"`
	JumpHostID      string `json:"jumpHostId,omitempty"`
	Note            string `json:"note,omitempty"`
	AIPolicy        string `enum:"readonly,ask-write,allow-all,deny" json:"aiPolicy,omitempty"`
	ResetHostKey    bool   `json:"resetHostKey,omitempty"`
}

type SSHTestResult struct {
	OK            bool    `json:"ok"`
	LatencyMS     float64 `json:"latencyMs"`
	ServerVersion string  `json:"serverVersion,omitempty"`
	Fingerprint   string  `json:"fingerprint,omitempty"`
	Error         string  `json:"error,omitempty"`
}

type SSHShell struct {
	ID        string  `json:"id"`
	HostID    string  `json:"hostId"`
	HostName  string  `json:"hostName"`
	Title     string  `json:"title"`
	Cols      int     `json:"cols"`
	Rows      int     `json:"rows"`
	CWD       string  `json:"cwd"`
	Status    string  `enum:"running,exited,closed" json:"status"`
	ExitCode  int     `json:"exitCode"`
	CreatedAt float64 `json:"createdAt"`
}

type SSHSFTPEntry struct {
	Name        string  `json:"name"`
	Path        string  `json:"path"`
	IsDir       bool    `json:"isDir"`
	IsSymlink   bool    `json:"isSymlink"`
	Size        float64 `json:"size"`
	ModTime     float64 `json:"modTime"`
	Mode        string  `json:"mode"`
	Permissions int     `json:"permissions"`
	Owner       string  `json:"owner"`
	Group       string  `json:"group"`
	UID         int     `json:"uid"`
	GID         int     `json:"gid"`
}

type SSHProcess struct {
	PID        int     `json:"pid"`
	User       string  `json:"user"`
	CPUPercent float64 `json:"cpuPercent"`
	MemPercent float64 `json:"memPercent"`
	RSSBytes   float64 `json:"rssBytes"`
	Command    string  `json:"command"`
}

type SSHMetrics struct {
	Timestamp        float64      `json:"timestamp"`
	LatencyMS        float64      `json:"latencyMs"`
	Hostname         string       `json:"hostname"`
	OS               string       `json:"os"`
	UptimeSec        float64      `json:"uptimeSec"`
	Load1            float64      `json:"load1"`
	Load5            float64      `json:"load5"`
	Load15           float64      `json:"load15"`
	CPUPercent       float64      `json:"cpuPercent"`
	CPUCores         int          `json:"cpuCores"`
	MemTotalBytes    float64      `json:"memTotalBytes"`
	MemUsedBytes     float64      `json:"memUsedBytes"`
	SwapTotalBytes   float64      `json:"swapTotalBytes"`
	SwapUsedBytes    float64      `json:"swapUsedBytes"`
	DiskMount        string       `json:"diskMount"`
	DiskTotalBytes   float64      `json:"diskTotalBytes"`
	DiskUsedBytes    float64      `json:"diskUsedBytes"`
	NetRxBytesPerSec float64      `json:"netRxBytesPerSec"`
	NetTxBytesPerSec float64      `json:"netTxBytesPerSec"`
	Processes        []SSHProcess `json:"processes"`
}

// --- Folder ops ---

type SSHFolderListRequest struct{}
type SSHFolderListResponseBody struct {
	Data []SSHFolder `json:"data"`
}
type SSHFolderListResponse struct {
	Body SSHFolderListResponseBody
}

var SSHFolderListOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/ssh/folders",
	OperationID: "ssh.folder.list",
	Summary:     "List SSH session folders",
	Tags:        []string{"ssh"},
}

type SSHFolderCreateRequestBody struct {
	Name      string `json:"name"`
	ParentID  string `json:"parentId,omitempty"`
	SortOrder int    `json:"sortOrder,omitempty"`
}
type SSHFolderCreateRequest struct {
	Body SSHFolderCreateRequestBody
}
type SSHFolderCreateResponseBody struct {
	Data SSHFolder `json:"data"`
}
type SSHFolderCreateResponse struct {
	Body SSHFolderCreateResponseBody
}

var SSHFolderCreateOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/ssh/folders",
	OperationID: "ssh.folder.create",
	Summary:     "Create an SSH session folder",
	Tags:        []string{"ssh"},
}

type SSHFolderUpdateRequestBody struct {
	Name      string `json:"name,omitempty"`
	ParentID  string `json:"parentId,omitempty"`
	SortOrder int    `json:"sortOrder,omitempty"`
}
type SSHFolderUpdateRequest struct {
	ID   string `path:"id" required:"true"`
	Body SSHFolderUpdateRequestBody
}
type SSHFolderUpdateResponseBody struct {
	Data SSHFolder `json:"data"`
}
type SSHFolderUpdateResponse struct {
	Body SSHFolderUpdateResponseBody
}

var SSHFolderUpdateOp = huma.Operation{
	Method:      http.MethodPatch,
	Path:        "/api/ssh/folders/{id}",
	OperationID: "ssh.folder.update",
	Summary:     "Update an SSH session folder",
	Tags:        []string{"ssh"},
}

type SSHFolderDeleteRequest struct {
	ID string `path:"id" required:"true"`
}
type SSHFolderDeleteResponse struct{}

var SSHFolderDeleteOp = huma.Operation{
	Method:      http.MethodDelete,
	Path:        "/api/ssh/folders/{id}",
	OperationID: "ssh.folder.delete",
	Summary:     "Delete an SSH session folder",
	Tags:        []string{"ssh"},
}

// --- Host ops ---

type SSHHostListRequest struct{}
type SSHHostListResponseBody struct {
	Data []SSHHost `json:"data"`
}
type SSHHostListResponse struct {
	Body SSHHostListResponseBody
}

var SSHHostListOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/ssh/hosts",
	OperationID: "ssh.host.list",
	Summary:     "List configured SSH hosts",
	Tags:        []string{"ssh"},
}

type SSHHostCreateRequest struct {
	Body SSHHostUpsertBody
}
type SSHHostCreateResponseBody struct {
	Data SSHHost `json:"data"`
}
type SSHHostCreateResponse struct {
	Body SSHHostCreateResponseBody
}

var SSHHostCreateOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/ssh/hosts",
	OperationID: "ssh.host.create",
	Summary:     "Create an SSH host",
	Tags:        []string{"ssh"},
}

type SSHHostUpdateRequest struct {
	ID   string `path:"id" required:"true"`
	Body SSHHostUpsertBody
}
type SSHHostUpdateResponseBody struct {
	Data SSHHost `json:"data"`
}
type SSHHostUpdateResponse struct {
	Body SSHHostUpdateResponseBody
}

var SSHHostUpdateOp = huma.Operation{
	Method:      http.MethodPatch,
	Path:        "/api/ssh/hosts/{id}",
	OperationID: "ssh.host.update",
	Summary:     "Update an SSH host",
	Tags:        []string{"ssh"},
}

type SSHHostDeleteRequest struct {
	ID string `path:"id" required:"true"`
}
type SSHHostDeleteResponse struct{}

var SSHHostDeleteOp = huma.Operation{
	Method:      http.MethodDelete,
	Path:        "/api/ssh/hosts/{id}",
	OperationID: "ssh.host.delete",
	Summary:     "Delete an SSH host",
	Tags:        []string{"ssh"},
}

type SSHHostTestRequestBody struct {
	HostID string             `json:"hostId,omitempty"`
	Draft  *SSHHostUpsertBody `json:"draft,omitempty"`
}
type SSHHostTestRequest struct {
	Body SSHHostTestRequestBody
}
type SSHHostTestResponseBody struct {
	Data SSHTestResult `json:"data"`
}
type SSHHostTestResponse struct {
	Body SSHHostTestResponseBody
}

var SSHHostTestOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/ssh/hosts/test",
	OperationID: "ssh.host.test",
	Summary:     "Test connectivity to an SSH host",
	Tags:        []string{"ssh"},
}

type SSHHostImportConfigRequestBody struct {
	ConfigPath string `json:"configPath,omitempty"`
	FolderID   string `json:"folderId,omitempty"`
}
type SSHHostImportConfigRequest struct {
	Body SSHHostImportConfigRequestBody
}
type SSHHostImportConfigResponseBody struct {
	Data []SSHHost `json:"data"`
}
type SSHHostImportConfigResponse struct {
	Body SSHHostImportConfigResponseBody
}

var SSHHostImportConfigOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/ssh/hosts/import",
	OperationID: "ssh.host.importConfig",
	Summary:     "Import SSH hosts from local ~/.ssh/config",
	Tags:        []string{"ssh"},
}

type SSHHostMetricsRequest struct {
	ID string `path:"id" required:"true"`
}
type SSHHostMetricsResponseBody struct {
	Data SSHMetrics `json:"data"`
}
type SSHHostMetricsResponse struct {
	Body SSHHostMetricsResponseBody
}

var SSHHostMetricsOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/ssh/hosts/{id}/metrics",
	OperationID: "ssh.host.metrics",
	Summary:     "Sample remote monitoring metrics for an SSH host",
	Tags:        []string{"ssh"},
}

// --- Shell ops ---

type SSHShellListRequest struct{}
type SSHShellListResponseBody struct {
	Data []SSHShell `json:"data"`
}
type SSHShellListResponse struct {
	Body SSHShellListResponseBody
}

var SSHShellListOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/ssh/shells",
	OperationID: "ssh.shell.list",
	Summary:     "List active interactive SSH shell tabs",
	Tags:        []string{"ssh"},
}

type SSHShellCreateRequestBody struct {
	HostID string `json:"hostId"`
	Cols   int    `json:"cols,omitempty"`
	Rows   int    `json:"rows,omitempty"`
}
type SSHShellCreateRequest struct {
	Body SSHShellCreateRequestBody
}
type SSHShellCreateResponseBody struct {
	Data SSHShell `json:"data"`
}
type SSHShellCreateResponse struct {
	Body SSHShellCreateResponseBody
}

var SSHShellCreateOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/ssh/shells",
	OperationID: "ssh.shell.create",
	Summary:     "Open an interactive SSH shell tab",
	Tags:        []string{"ssh"},
}

type SSHShellDeleteRequest struct {
	ID string `path:"id" required:"true"`
}
type SSHShellDeleteResponse struct{}

var SSHShellDeleteOp = huma.Operation{
	Method:      http.MethodDelete,
	Path:        "/api/ssh/shells/{id}",
	OperationID: "ssh.shell.delete",
	Summary:     "Close an interactive SSH shell tab",
	Tags:        []string{"ssh"},
}

// --- SFTP ops ---

type SSHSFTPListRequest struct {
	ID   string `path:"id" required:"true"`
	Path string `query:"path"`
}
type SSHSFTPListResponseBody struct {
	Path   string         `json:"path"`
	Parent string         `json:"parent"`
	Home   string         `json:"home"`
	Data   []SSHSFTPEntry `json:"data"`
}
type SSHSFTPListResponse struct {
	Body SSHSFTPListResponseBody
}

var SSHSFTPListOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/ssh/hosts/{id}/sftp/list",
	OperationID: "ssh.sftp.list",
	Summary:     "List remote directory entries via SFTP",
	Tags:        []string{"ssh"},
}

type SSHSFTPMkdirRequestBody struct {
	Path string `json:"path"`
}
type SSHSFTPMkdirRequest struct {
	ID   string `path:"id" required:"true"`
	Body SSHSFTPMkdirRequestBody
}
type SSHSFTPMkdirResponse struct{}

var SSHSFTPMkdirOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/ssh/hosts/{id}/sftp/mkdir",
	OperationID: "ssh.sftp.mkdir",
	Summary:     "Create a remote directory via SFTP",
	Tags:        []string{"ssh"},
}

type SSHSFTPRenameRequestBody struct {
	OldPath string `json:"oldPath"`
	NewPath string `json:"newPath"`
}
type SSHSFTPRenameRequest struct {
	ID   string `path:"id" required:"true"`
	Body SSHSFTPRenameRequestBody
}
type SSHSFTPRenameResponse struct{}

var SSHSFTPRenameOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/ssh/hosts/{id}/sftp/rename",
	OperationID: "ssh.sftp.rename",
	Summary:     "Rename or move a remote file/directory via SFTP",
	Tags:        []string{"ssh"},
}

type SSHSFTPDeleteRequestBody struct {
	Path string `json:"path"`
}
type SSHSFTPDeleteRequest struct {
	ID   string `path:"id" required:"true"`
	Body SSHSFTPDeleteRequestBody
}
type SSHSFTPDeleteResponse struct{}

var SSHSFTPDeleteOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/ssh/hosts/{id}/sftp/delete",
	OperationID: "ssh.sftp.delete",
	Summary:     "Delete a remote file or directory via SFTP",
	Tags:        []string{"ssh"},
}

type SSHSFTPReadRequest struct {
	ID   string `path:"id" required:"true"`
	Path string `query:"path" required:"true"`
}
type SSHSFTPReadResponseBody struct {
	Path      string `json:"path"`
	Content   string `json:"content"`
	Truncated bool   `json:"truncated"`
}
type SSHSFTPReadResponse struct {
	Body SSHSFTPReadResponseBody
}

var SSHSFTPReadOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/ssh/hosts/{id}/sftp/read",
	OperationID: "ssh.sftp.read",
	Summary:     "Read a remote text file via SFTP",
	Tags:        []string{"ssh"},
}

type SSHSFTPWriteRequestBody struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}
type SSHSFTPWriteRequest struct {
	ID   string `path:"id" required:"true"`
	Body SSHSFTPWriteRequestBody
}
type SSHSFTPWriteResponseBody struct {
	Path  string  `json:"path"`
	Bytes float64 `json:"bytes"`
}
type SSHSFTPWriteResponse struct {
	Body SSHSFTPWriteResponseBody
}

var SSHSFTPWriteOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/ssh/hosts/{id}/sftp/write",
	OperationID: "ssh.sftp.write",
	Summary:     "Write a remote text file via SFTP",
	Tags:        []string{"ssh"},
}
