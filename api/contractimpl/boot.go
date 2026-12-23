// Package contractimpl holds the hand-written implementations behind the
// frontend contract in api/contract.
//
// A feature is implemented by handling its operation id here; everything else
// falls through to the contract package's zero value, which keeps every route
// answering with a correctly shaped body while the rest is still being built.
package contractimpl

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/thejerf/suture/v4"
	"gorm.io/gorm"

	"auth/api/contract"
	"auth/internal/core/memory"
	"auth/internal/core/planmode"
	"auth/internal/core/prewalk"
	"auth/internal/gateway"
	"auth/internal/gateway/platform/qqbot"
	"auth/internal/host/agentconfig"
	"auth/internal/host/doctor"
	"auth/internal/host/platform"
	"auth/internal/host/search"
	"auth/internal/host/sysmon"
	"auth/internal/llm"
	"auth/internal/llm/statistics"
	"auth/internal/security/egress"
	"auth/internal/workspace/jobs"
	"auth/internal/workspace/lsp"
	"auth/internal/workspace/mcp"
	"auth/internal/workspace/mqttbox"
	"auth/internal/workspace/plugins"
	"auth/internal/workspace/redisbox"
	"auth/internal/workspace/snapshot"
	"auth/internal/workspace/sshbox"
	"auth/internal/workspace/terminal"
	"auth/internal/workspace/tools/memorytool"
	"auth/internal/workspace/tools/mqtttool"
	"auth/internal/workspace/tools/redistool"
	"auth/internal/workspace/tools/sshtool"
	"auth/internal/workspace/tools/web"
	"auth/model"
	"auth/service/balance"
	"auth/utils"
)

// Deps is what the implemented operations need to answer.
type Deps struct {
	Statistics *statistics.Store
	Doctor     *doctor.Store
	Lifetime   context.Context
	Balances   *balance.Manager
	// Directory is the absolute path this server works in. It backs the default
	// location and the project the UI sees before anything else is opened.
	Directory string
	// Version is reported by server.info.
	Version string
	// StartedAt is reported as a project's creation time on first sight.
	StartedAt time.Time
	// DB overrides the default connection. Tests inject their own; the server
	// leaves it nil and uses the process-wide handle.
	DB *gorm.DB
	// MCP overrides the pool the MCP operations talk to. The server leaves it nil
	// and uses the process-wide one; a caller that owns a pool of its own — a test
	// with a temporary home — supplies it here.
	MCP *mcp.Pool
	// LSP overrides the process-wide LSP pool (used by tests).
	LSP *lsp.Pool
	// Runs owns each session's live turn. It is a pointer because the dispatcher
	// has a value receiver: the registry has to outlive any one copy of Deps, or
	// Stop would look in a map no turn ever wrote to.
	Runs            *runRegistry
	ProviderAuth    *providerAuthRegistry
	WebSearch       *web.SearchStore
	Search          *search.Manager
	Gateway         *gateway.Manager
	QQQRBind        *qqbot.QRBindManager
	Sysmon          *sysmon.Monitor
	Snapshots       *snapshot.Store
	Jobs            *jobs.Manager
	Terminals       *terminal.Manager
	Egress          *egress.Service
	ShellSnapshots  *platform.ShellSnapshotManager
	Memory          *memory.Manager
	MemoryMCP       *memorytool.MCPServer
	MsgCache        *MessagePageCache
	SSH             *sshbox.Manager
	SSHMCP          *sshtool.MCPServer
	SSHMetricsCache *sshMetricsSampleCache
	Redis           *redisbox.Manager
	RedisMCP        *redistool.MCPServer
	MQTT            *mqttbox.Manager
	MQTTMCP         *mqtttool.MCPServer
	Plugins         *plugins.Manager
	PrewalkStartup  prewalk.StartupOptions
	// Supervisor is the root supervision tree. Each session's prompt drain is
	// registered under it as a child supervisor, so a panic in the drain is
	// recovered and logged instead of taking the process down, and a stopped
	// turn's subtree can be torn down. Tests leave it nil and get a plain
	// goroutine with its own recover.
	Supervisor *suture.Supervisor
}

var (
	runtimeSettingsMu   sync.Mutex
	acpCommandsHookOnce sync.Once
)

// PrepareDeps initializes process-wide shared registries on d so multiple callers
// (the HTTP dispatcher and the IM gateway backend) share the exact same live state.
func PrepareDeps(d Deps) Deps {
	if d.Balances == nil {
		d.Balances = balance.NewManager()
	}
	if d.StartedAt.IsZero() {
		d.StartedAt = time.Now()
	}
	if d.Runs == nil {
		d.Runs = newRunRegistry()
	}
	if d.Supervisor != nil {
		d.Runs.sup = d.Supervisor
	}
	if d.ProviderAuth == nil {
		d.ProviderAuth = newProviderAuthRegistry()
	}
	if d.QQQRBind == nil {
		d.QQQRBind = qqbot.NewQRBindManager()
	}
	if d.Search != nil {
		setActiveSearchManager(d.Search)
	}
	if d.Directory == "" {
		if wd, err := os.Getwd(); err == nil {
			d.Directory = wd
		}
	}
	if d.Sysmon == nil {
		cfg := utils.Current()
		dbPath := strings.TrimSpace(cfg.DSN)
		if dbPath == "" || strings.Contains(dbPath, "://") {
			dbPath = "./data/auth.db"
		}
		logDir := strings.TrimSpace(cfg.Log.Director)
		if logDir == "" {
			logDir = "./data/logs"
		}
		d.Sysmon = sysmon.New(sysmon.Config{
			StartedAt: d.StartedAt,
			DataDir:   "./data",
			DBPath:    dbPath,
			LogDir:    logDir,
		})
		if d.Lifetime != nil {
			d.Sysmon.Start(d.Lifetime)
		}
	}
	if d.Jobs == nil {
		d.Jobs = newJobManager(d)
	}
	if d.Terminals == nil {
		d.Terminals = newTerminalManager(d)
	}
	if d.Egress == nil {
		d.Egress = newEgressService(d)
	}
	if d.ShellSnapshots == nil {
		d.ShellSnapshots = platform.NewShellSnapshotManager()
	}
	if d.Memory == nil {
		d.Memory = newMemoryManager(d)
	}
	if d.MemoryMCP == nil && d.Memory != nil {
		d.MemoryMCP = memorytool.NewMCPServer(d.Memory)
	}
	if d.SSH == nil {
		d.SSH = newSSHManager(d)
	}
	if d.SSHMCP == nil && d.SSH != nil {
		d.SSHMCP = sshtool.NewMCPServer(d.SSH)
	}
	if d.SSHMCP != nil {
		d.SSHMCP.SetAuthorizer(d.authorizeBuiltinMCPTool)
	}
	if d.SSHMetricsCache == nil {
		d.SSHMetricsCache = newSSHMetricsSampleCache()
	}
	if d.Redis == nil {
		d.Redis = newRedisManager(d)
	}
	if d.RedisMCP == nil && d.Redis != nil {
		d.RedisMCP = redistool.NewMCPServer(d.Redis)
	}
	if d.RedisMCP != nil {
		d.RedisMCP.SetAuthorizer(d.authorizeBuiltinMCPTool)
	}
	if d.MQTT == nil {
		d.MQTT = newMQTTManager()
	}
	if d.MQTTMCP == nil && d.MQTT != nil {
		d.MQTTMCP = mqtttool.NewMCPServer(d.MQTT)
	}
	if d.MQTTMCP != nil {
		d.MQTTMCP.SetAuthorizer(d.authorizeBuiltinMCPTool)
	}
	if d.Plugins == nil {
		d.Plugins = plugins.NewManager(agentconfig.Home())
	}
	setActivePluginsManager(d.Plugins)
	if db, err := d.db(); err == nil && db != nil {
		syncKnownSecrets(db)
	}
	return d
}

// New returns the dispatcher for the implemented operations. An operation it
// does not handle returns nil, which the contract layer turns into the zero
// value of that operation's response.
func New(d Deps) contract.Handler {
	acpCommandsHookOnce.Do(func() {
		llm.SetACPCommandsChangedHook(func() {
			contract.PublishTypedEvent("command.updated", map[string]any{})
		})
	})
	d = PrepareDeps(d)

	return func(ctx context.Context, opID string, in any) (any, error) {
		switch opID {
		case "location.reload", "experimental.config.update", "config.egress.update", "memory.config.update", "model.config.update", "model.catalog.config.update", "prewalk.settings.update", "team.save", "team.delete", "lsp.enable", "lsp.disable", "toolbox.settings.update":
			runtimeSettingsMu.Lock()
			defer runtimeSettingsMu.Unlock()
		}
		switch opID {
		case "location.reload":
			return d.locationReload()
		case "location.reveal":
			return d.locationReveal(in.(*contract.LocationRevealRequest))
		case "location.openPath":
			return d.locationOpenPath(in.(*contract.LocationOpenPathRequest))
		case "location.openEditor":
			return d.locationOpenEditor(in.(*contract.LocationOpenEditorRequest))
		case "location.pickDirectory":
			return d.locationPickDirectory(in.(*contract.LocationPickDirectoryRequest))
		case "memory.overview":
			return d.memoryOverview(ctx, in.(*contract.MemoryOverviewRequest))
		case "memory.config.update":
			return d.memoryConfigUpdate(ctx, in.(*contract.MemoryConfigUpdateRequest))
		case "memory.item.list":
			return d.memoryItemList(ctx, in.(*contract.MemoryItemListRequest))
		case "memory.item.create":
			return d.memoryItemCreate(ctx, in.(*contract.MemoryItemCreateRequest))
		case "memory.item.update":
			return d.memoryItemUpdate(ctx, in.(*contract.MemoryItemUpdateRequest))
		case "memory.item.weight":
			return d.memoryItemWeight(ctx, in.(*contract.MemoryItemWeightRequest))
		case "memory.item.archive":
			return d.memoryItemArchive(ctx, in.(*contract.MemoryItemArchiveRequest))
		case "memory.item.restore":
			return d.memoryItemRestore(ctx, in.(*contract.MemoryItemIDRequest))
		case "memory.item.delete":
			return d.memoryItemDelete(ctx, in.(*contract.MemoryItemIDRequest))
		case "memory.dream.run":
			return d.memoryDreamRun(ctx)
		case "memory.dream.runs":
			return d.memoryDreamRuns(ctx, in.(*contract.MemoryDreamRunsRequest))
		case "memory.dream.proposals":
			return d.memoryDreamProposals(ctx, in.(*contract.MemoryDreamProposalsRequest))
		case "memory.dream.proposal.approve":
			return d.memoryProposalApprove(ctx, in.(*contract.MemoryProposalIDRequest))
		case "memory.dream.proposal.reject":
			return d.memoryProposalReject(ctx, in.(*contract.MemoryProposalIDRequest))
		case "memory.embedding.test":
			return d.memoryEmbeddingTest(ctx, in.(*contract.MemoryEmbeddingTestRequest))
		case "memory.embedding.rebuild":
			return d.memoryEmbeddingRebuild(ctx)
		case "statistics.report":
			return d.statisticsReport(in.(*contract.StatisticsReportRequest))
		case "statistics.page":
			return d.statisticsPage(in.(*contract.StatisticsReportRequest))
		case "statistics.today":
			return d.statisticsToday(in.(*contract.StatisticsTodayRequest))
		case "statistics.logs":
			return d.statisticsLogs(in.(*contract.StatisticsLogsRequest))
		case "statistics.settings.update":
			return d.statisticsSettingsUpdate(in.(*contract.StatisticsSettingsUpdateRequest))
		case "statistics.clear":
			return d.statisticsClear(in.(*contract.StatisticsClearRequest))
		case "provider.balance.list":
			return d.providerBalanceList()
		case "provider.balance.refresh":
			return d.providerBalanceRefresh(ctx, in.(*contract.ProviderBalanceRefreshRequest))
		case "session.canvas.show":
			return d.canvasShow(in.(*contract.CanvasShowRequest))
		case "session.canvas.frame":
			return d.canvasFrame(in.(*contract.CanvasFrameRequest))
		case "session.canvas.report":
			return d.canvasReport(in.(*contract.CanvasReportRequest))
		case "canvas.resource":
			return d.canvasResource(in.(*contract.CanvasResourceRequest))
		case "personal.files.list", "personal.files.mkdir", "personal.files.download":
			return d.personalFile(ctx, opID, in.(*contract.PersonalFileRequest), nil)
		case "personal.files.upload":
			req := in.(*contract.PersonalFileUploadRequest)
			return d.personalFile(ctx, opID, &req.PersonalFileRequest, req.RawBody)
		case "fs.read":
			return d.fileRead(in.(*contract.FsReadRequest))
		case "fs.list":
			return d.fileList(in.(*contract.FsListRequest))
		case "fs.upload":
			return d.fileUpload(ctx, in.(*contract.FsUploadRequest))
		case "fs.mkdir":
			return d.fileMkdir(in.(*contract.FsMkdirRequest))
		case "fs.rename":
			return d.fileRename(in.(*contract.FsRenameRequest))
		case "fs.find":
			return d.fileFind(ctx, in.(*contract.FsFindRequest))
		case "experimental.fs.watch":
			req := in.(*contract.ExperimentalFsWatchRequest)
			return &contract.ExperimentalFsWatchResponse{}, d.setWatch(req.LocationDirectory, req.Body.Path, true)
		case "experimental.fs.unwatch":
			req := in.(*contract.ExperimentalFsUnwatchRequest)
			return &contract.ExperimentalFsUnwatchResponse{}, d.setWatch(req.LocationDirectory, req.Body.Path, false)
		case "experimental.fs.write":
			return d.fileWrite(in.(*contract.ExperimentalFsWriteRequest))
		case "experimental.job.list":
			return d.experimentalJobList(in.(*contract.ExperimentalJobListRequest))
		case "experimental.job.cancel":
			return d.experimentalJobCancel(in.(*contract.ExperimentalJobCancelRequest))
		case "experimental.flag.get":
			return d.flagGet(in)
		case "experimental.skill.file":
			return d.skillFile(in.(*contract.ExperimentalSkillFileRequest))
		case "plugin.list":
			return d.pluginList(in.(*contract.PluginListRequest))
		case "plugin.inspect":
			return d.pluginInspect(ctx, in.(*contract.PluginInspectRequest))
		case "plugin.install":
			return d.pluginInstall(ctx, in.(*contract.PluginInstallRequest))
		case "plugin.enable":
			return d.pluginToggle(in.(*contract.PluginToggleRequest), true)
		case "plugin.disable":
			return d.pluginToggle(in.(*contract.PluginToggleRequest), false)
		case "plugin.remove":
			return d.pluginRemove(in.(*contract.PluginRemoveRequest))
		case "experimental.media.get":
			return d.mediaGet(in.(*contract.ExperimentalMediaGetRequest))
		case "websearch.settings.get":
			return d.webSearchSettings()
		case "prewalk.settings.get":
			return d.prewalkView()
		case "prewalk.settings.update":
			return d.prewalkUpdate(in.(*contract.PrewalkUpdateRequest))
		case "migration.coddy.scan":
			return d.migrationCoddyScan(in.(*contract.MigrationCoddyScanRequest))
		case "migration.coddy.run":
			return d.migrationCoddyRun(in.(*contract.MigrationCoddyRunRequest))
		case "migration.coddy.status":
			return d.migrationCoddyStatus()
		case "migration.opencode.scan":
			return d.migrationOpenCodeScan(in.(*contract.MigrationOpenCodeScanRequest))
		case "migration.opencode.run":
			return d.migrationOpenCodeRun(in.(*contract.MigrationOpenCodeRunRequest))
		case "migration.opencode.status":
			return d.migrationOpenCodeStatus()
		case "search.status":
			return d.searchStatus()
		case "search.settings.update":
			return d.searchSettingsUpdate(in.(*contract.SearchSettingsUpdateRequest))
		case "search.rebuild":
			return d.searchRebuild()
		case "search.index.clear":
			return d.searchIndexClear()
		case "search.messages":
			return d.searchMessages(ctx, in.(*contract.SearchMessagesRequest))
		case "gateway.channel.list":
			return d.gatewayChannelList()
		case "gateway.channel.create":
			return d.gatewayChannelCreate(in.(*contract.GatewayChannelCreateRequest))
		case "gateway.channel.update":
			return d.gatewayChannelUpdate(in.(*contract.GatewayChannelUpdateRequest))
		case "gateway.channel.delete":
			return d.gatewayChannelDelete(in.(*contract.GatewayChannelDeleteRequest))
		case "gateway.channel.start":
			return d.gatewayChannelStart(in.(*contract.GatewayChannelActionRequest))
		case "gateway.channel.stop":
			return d.gatewayChannelStop(in.(*contract.GatewayChannelActionRequest))
		case "gateway.channel.test":
			return d.gatewayChannelTest(ctx, in.(*contract.GatewayChannelTestRequest))
		case "gateway.channel.share":
			return d.gatewayChannelShare(ctx, in.(*contract.GatewayChannelActionRequest))
		case "gateway.qq.qr.create":
			return d.gatewayQQQRCreate(ctx)
		case "gateway.qq.qr.poll":
			return d.gatewayQQQRPoll(ctx, in.(*contract.GatewayQQQRPollRequest))
		case "gateway.binding.list":
			return d.gatewayBindingList(in.(*contract.GatewayBindingListRequest))
		case "gateway.binding.delete":
			return d.gatewayBindingDelete(in.(*contract.GatewayBindingDeleteRequest))
		case "ssh.folder.list":
			return d.sshFolderList(ctx)
		case "ssh.folder.create":
			return d.sshFolderCreate(ctx, in.(*contract.SSHFolderCreateRequest))
		case "ssh.folder.update":
			return d.sshFolderUpdate(ctx, in.(*contract.SSHFolderUpdateRequest))
		case "ssh.folder.delete":
			return d.sshFolderDelete(ctx, in.(*contract.SSHFolderDeleteRequest))
		case "ssh.host.list":
			return d.sshHostList(ctx)
		case "ssh.host.create":
			return d.sshHostCreate(ctx, in.(*contract.SSHHostCreateRequest))
		case "ssh.host.update":
			return d.sshHostUpdate(ctx, in.(*contract.SSHHostUpdateRequest))
		case "ssh.host.delete":
			return d.sshHostDelete(ctx, in.(*contract.SSHHostDeleteRequest))
		case "ssh.host.test":
			return d.sshHostTest(ctx, in.(*contract.SSHHostTestRequest))
		case "ssh.host.importConfig":
			return d.sshHostImportConfig(ctx, in.(*contract.SSHHostImportConfigRequest))
		case "ssh.host.metrics":
			return d.sshHostMetrics(ctx, in.(*contract.SSHHostMetricsRequest))
		case "ssh.shell.list":
			return d.sshShellList()
		case "ssh.shell.create":
			return d.sshShellCreate(ctx, in.(*contract.SSHShellCreateRequest))
		case "ssh.shell.delete":
			return d.sshShellDelete(in.(*contract.SSHShellDeleteRequest))
		case "ssh.sftp.list":
			return d.sshSFTPList(ctx, in.(*contract.SSHSFTPListRequest))
		case "ssh.sftp.mkdir":
			return d.sshSFTPMkdir(ctx, in.(*contract.SSHSFTPMkdirRequest))
		case "ssh.sftp.rename":
			return d.sshSFTPRename(ctx, in.(*contract.SSHSFTPRenameRequest))
		case "ssh.sftp.delete":
			return d.sshSFTPDelete(ctx, in.(*contract.SSHSFTPDeleteRequest))
		case "ssh.sftp.read":
			return d.sshSFTPRead(ctx, in.(*contract.SSHSFTPReadRequest))
		case "ssh.sftp.write":
			return d.sshSFTPWrite(ctx, in.(*contract.SSHSFTPWriteRequest))
		case "toolbox.settings.get":
			return d.toolboxSettingsGet()
		case "toolbox.settings.update":
			return d.toolboxSettingsUpdate(in.(*contract.ToolboxSettingsUpdateRequest))
		case "redis.connection.list":
			return d.redisConnectionList(ctx)
		case "redis.connection.create":
			return d.redisConnectionCreate(ctx, in.(*contract.RedisConnectionCreateRequest))
		case "redis.connection.update":
			return d.redisConnectionUpdate(ctx, in.(*contract.RedisConnectionUpdateRequest))
		case "redis.connection.delete":
			return d.redisConnectionDelete(ctx, in.(*contract.RedisConnectionDeleteRequest))
		case "redis.connection.test":
			return d.redisConnectionTest(ctx, in.(*contract.RedisConnectionTestRequest))
		case "websearch.settings.update":
			return d.webSearchUpdate(in.(*contract.WebSearchUpdateRequest))
		case "websearch.test":
			return d.webSearchTest(ctx, in.(*contract.WebSearchTestRequest))
		case "websearch.providers":
			return d.webSearchProviders(in.(*contract.WebsearchProvidersRequest))
		case "server.info":
			return d.serverInfo()
		case "server.metrics":
			return d.serverMetrics(ctx)
		case "server.gc":
			return d.serverGC()
		case "server.goroutines":
			return d.serverGoroutines()
		case "server.version.get":
			return d.serverVersion()
		case "server.version.check":
			return d.serverVersionCheck(ctx)
		case "location.get":
			return d.locationGet(in)
		case "kv.list":
			return d.kvList(ctx, in.(*contract.KVListRequest))
		case "kv.set":
			return d.kvSet(ctx, in.(*contract.KVSetRequest))
		case "kv.delete":
			return d.kvDelete(ctx, in.(*contract.KVDeleteRequest))
		case "vcs.init":
			return d.vcsInit(ctx, in.(*contract.VcsInitRequest))
		case "vcs.status":
			return d.vcsStatus(ctx, in.(*contract.VcsStatusRequest))
		case "vcs.diff":
			return d.vcsDiff(ctx, in.(*contract.VcsDiffRequest))
		case "vcs.get":
			return d.vcsGet(ctx, in.(*contract.VcsGetRequest))
		case "vcs.branch.list":
			return d.vcsBranches(ctx, in.(*contract.VcsBranchListRequest))
		case "worktree.refresh":
			return d.worktreeRefresh(ctx, in.(*contract.WorktreeRefreshRequest))
		case "worktree.create":
			return d.worktreeCreate(ctx, in.(*contract.WorktreeCreateRequest))
		case "worktree.remove":
			return d.worktreeRemove(ctx, in.(*contract.WorktreeRemoveRequest))
		case "session.diff":
			return d.sessionDiff(in.(*contract.SessionDiffRequest))
		case "session.move":
			return d.sessionMove(ctx, in.(*contract.SessionMoveRequest))
		case "worktree.list":
			return d.worktreeList(ctx, in.(*contract.WorktreeListRequest))
		case "project.list":
			return d.projectList(in)
		case "project.update":
			return d.projectUpdate(in)
		case "session.active":
			return &contract.SessionActiveResponse{Body: contract.SessionActiveResponseBody{Data: d.Runs.snapshot()}}, nil
		case "session.list":
			return d.sessionList(in)
		case "session.create":
			return d.sessionCreate(in)
		case "session.get":
			return d.sessionGet(in)
		case "session.remove":
			return d.sessionRemove(in.(*contract.SessionRemoveRequest))
		case "session.view":
			return d.sessionView(in)
		case "session.message.list":
			return d.sessionMessageList(in)
		case "session.message.get":
			return d.sessionMessageGet(in)
		case "session.goal.get":
			return d.sessionGoal(string(in.(*contract.SessionGoalRequest).SessionID), "status")
		case "session.goal.remove":
			return d.sessionGoal(string(in.(*contract.SessionGoalRequest).SessionID), "clear")
		case "session.goal.update":
			r := in.(*contract.SessionGoalUpdateRequest)
			return d.sessionGoal(string(r.SessionID), r.Body.Action)
		case "session.prompt":
			return d.sessionPrompt(ctx, in)
		case "session.interrupt":
			return d.sessionInterrupt(ctx, in)
		case "experimental.session.wait":
			return d.sessionWait(ctx, in.(*contract.ExperimentalSessionWaitRequest))

		case "session.shell":
			return d.sessionShell(in.(*contract.SessionShellRequest))
		case "shell.get":
			return d.shellGet(in.(*contract.ShellGetRequest))
		case "shell.list":
			return d.shellList(in.(*contract.ShellListRequest))
		case "shell.output":
			return d.shellOutput(in.(*contract.ShellOutputRequest))
		case "shell.remove":
			return d.shellRemove(in.(*contract.ShellRemoveRequest))
		case "terminal.list":
			return d.terminalList(in.(*contract.TerminalListRequest))
		case "terminal.create":
			return d.terminalCreate(ctx, in.(*contract.TerminalCreateRequest))
		case "terminal.update":
			return d.terminalUpdate(in.(*contract.TerminalUpdateRequest))
		case "terminal.delete":
			return d.terminalDelete(in.(*contract.TerminalDeleteRequest))
		case "terminal.restore.list":
			return d.terminalRestoreList(ctx, in.(*contract.TerminalRestoreListRequest))
		case "terminal.restore.apply":
			return d.terminalRestoreApply(ctx, in.(*contract.TerminalRestoreApplyRequest))
		case "terminal.restore.clear":
			return d.terminalRestoreClear(ctx, in.(*contract.TerminalRestoreClearRequest))
		case "session.command":
			return d.sessionCommand(ctx, in)
		case "command.list":
			return d.commandList(in)
		case "session.inbox.list":
			return d.sessionInboxList(in)
		case "session.inbox.cancel":
			return d.sessionInboxCancel(in)
		case "session.inbox.update":
			return d.sessionInboxUpdate(ctx, in)
		case "session.update":
			return d.sessionUpdate(ctx, in)
		case "session.tree.get":
			return d.treeGet(in.(*contract.SessionTreeRequest))
		case "session.tree.select":
			return d.treeSelect(in.(*contract.SessionTreeSelectRequest))
		case "session.revert.stage":
			return d.sessionRevertStage(ctx, in)
		case "session.revert.commit":
			return d.sessionRevertCommit(in)
		case "session.revert.clear":
			return d.sessionRevertClear(ctx, in)
		case "session.generate":
			return d.sessionGenerate(ctx, in.(*contract.SessionGenerateRequest))
		case "session.compact":
			return d.sessionCompact(ctx, in)
		case "session.acpMode.set":
			return d.sessionSetACPMode(in)
		case "session.acpConfig.set":
			return d.sessionSetACPConfig(ctx, in)
		case "session.acpSubagent.open":
			return d.sessionACPSubagentOpen(in)
		case "session.switchModel":
			return d.sessionSwitchModel(in)
		case "session.switchAgent":
			return d.sessionSwitchAgent(in)
		case "permission.request.list":
			return d.permissionRequestList(in)
		case "permission.saved.list":
			return d.permissionSavedList(in)
		case "session.permission.list":
			return d.sessionPermissionList(in)
		case "session.permission.reply":
			return d.sessionPermissionReply(in)
		case "form.list":
			return d.formList(in)
		case "session.form.list":
			return d.sessionFormList(in)
		case "session.form.reply":
			return d.sessionFormReply(in)
		case "session.form.cancel":
			return d.sessionFormCancel(in)
		case "config.prompts.list":
			return d.listTemplates()
		case "config.prompts.save":
			return d.saveTemplate(in.(*contract.ConfigPromptsSaveRequest))
		case "config.get":
			return d.configGet()
		case "config.shells":
			return d.configShells(in)
		case "config.shell.test":
			return d.configShellTest(ctx, in.(*contract.ConfigShellTestRequest))
		case "config.browsers":
			return d.configBrowsers()
		case "config.editors":
			return d.configEditors()
		case "config.backup.export":
			return d.configBackupExport(ctx)
		case "config.backup.import":
			return d.configBackupImport(ctx, in.(*contract.ConfigBackupImportRequest))
		case "config.egress.get":
			return d.configEgressGet()
		case "config.egress.update":
			return d.configEgressUpdate(in.(*contract.ConfigEgressUpdateRequest))
		case "config.logs.export":
			return d.configLogsExport()
		case "experimental.config.update":
			return d.experimentalConfigUpdate(in)
		case "lsp.list":
			return d.lspList(in.(*contract.LspListRequest))
		case "lsp.enable":
			return d.lspEnable(in.(*contract.LspToggleRequest))
		case "lsp.disable":
			return d.lspDisable(in.(*contract.LspToggleRequest))
		case "model.list":
			return d.modelList(in)
		case "model.config.list":
			return d.modelConfigList(in)
		case "model.config.update":
			return d.modelConfigUpdate(in)
		case "model.catalog.get":
			return d.modelCatalogGet()
		case "model.catalog.config.update":
			return d.modelCatalogConfigUpdate(in.(*contract.ModelCatalogConfigUpdateRequest))
		case "model.catalog.sync":
			return d.modelCatalogSync(ctx)
		case "model.catalog.export":
			return d.modelCatalogExport()
		case "model.catalog.import":
			return d.modelCatalogImport(in.(*contract.ModelCatalogImportRequest))
		case "model.catalog.reset":
			return d.modelCatalogReset()
		case "model.benchmarks.list":
			return d.modelBenchmarksList()
		case "provider.list":
			return d.providerList(in)
		case "provider.clientPresets":
			return d.providerClientPresets()
		case "provider.create":
			return d.providerCreate(ctx, in)
		case "provider.update":
			return d.providerUpdate(ctx, in)
		case "provider.remove":
			return d.providerRemove(in)
		case "provider.probe":
			return d.providerProbe(ctx, in)
		case "provider.models":
			return d.providerModels(ctx, in)
		case "provider.auth.status":
			return d.providerAuthStatus(in.(*contract.ProviderAuthStatusRequest))
		case "provider.auth.logout":
			return d.providerAuthLogout(ctx, in.(*contract.ProviderAuthLogoutRequest))
		case "provider.auth.device.start":
			return d.providerAuthDeviceStart(ctx, in.(*contract.ProviderAuthDeviceStartRequest))
		case "provider.auth.device.poll":
			return d.providerAuthDevicePoll(in.(*contract.ProviderAuthDevicePollRequest))
		case "provider.auth.device.cancel":
			return d.providerAuthDeviceCancel(in.(*contract.ProviderAuthDeviceCancelRequest))
		case "provider.auth.device.paste":
			return d.providerAuthDevicePaste(in.(*contract.ProviderAuthDevicePasteRequest))
		case "provider.acp.inspect":
			return d.providerACPInspect(ctx, in)
		case "provider.acp.status":
			return d.providerACPStatus(in)
		case "provider.acp.restart":
			return d.providerACPRestart(in)
		case "provider.acp.detect":
			return d.providerACPDetect()
		case "provider.acp.sessions.list":
			return d.providerACPSessionsList(ctx, in)
		case "provider.acp.sessions.attach":
			return d.providerACPSessionsAttach(in)
		case "provider.acp.sessions.delete":
			return d.providerACPSessionsDelete(ctx, in)
		case "provider.local.detect":
			return d.providerLocalDetect(ctx)
		case "model.doctor.list":
			return d.modelDoctorList()
		case "model.doctor.run":
			return d.modelDoctorRun(ctx, in)
		case "agent.list":
			return d.agentList(in)
		case "team.list":
			return d.teamList(in)
		case "team.save":
			return d.teamSave(in)
		case "team.delete":
			return d.teamDelete(in)
		case "session.team.set":
			return d.sessionTeamSet(in)
		case "skill.list":
			return d.skillList(in)
		case "skill.get":
			return d.skillGet(in)
		case "skill.enable":
			return d.skillEnable(in)
		case "skill.disable":
			return d.skillDisable(in)
		case "mcp.list":
			return d.mcpList(ctx, in)
		case "mcp.resource.catalog":
			return d.mcpResourceCatalog(ctx, in)
		case "experimental.mcp.connect":
			return d.mcpConnect(ctx, in)
		case "experimental.mcp.disconnect":
			return d.mcpDisconnect(ctx, in)
		case "mcp.server.get":
			return d.mcpServerGet(ctx, in)
		case "mcp.server.set":
			return d.mcpServerSet(ctx, in)
		case "mcp.server.remove":
			return d.mcpServerRemove(ctx, in)
		}
		// A declared operation this dispatcher does not answer still gets a valid
		// empty body, which is why a missing feature and an empty one look
		// identical from the client. Record it once so the gap is greppable.
		reportUnimplemented(opID)
		return nil, huma.Error501NotImplemented(opID + " is not supported on this server")
	}
}

// db is the write handle: anything that creates or changes a row uses it.
func (d Deps) db() (*gorm.DB, error) {
	if d.DB != nil {
		return d.DB, nil
	}
	handle := model.GetDB()
	if handle == nil {
		return nil, humaUnavailable()
	}
	return handle, nil
}

// rdb is the read handle: SQLite opens a separate, concurrent pool for it.
func (d Deps) rdb() (*gorm.DB, error) {
	if d.DB != nil {
		return d.DB, nil
	}
	handle := model.GetReadDB()
	if handle == nil {
		return nil, humaUnavailable()
	}
	return handle, nil
}

func (d Deps) serverInfo() (any, error) {
	uploads, err := privateUploads()
	if err != nil {
		return nil, err
	}
	hostname, _ := os.Hostname()
	serveURL := "http://localhost:4007"
	if addr := strings.TrimSpace(utils.Current().ServeAt); addr != "" {
		if strings.HasPrefix(addr, "http://") || strings.HasPrefix(addr, "https://") {
			serveURL = addr
		} else if strings.HasPrefix(addr, ":") {
			serveURL = "http://localhost" + addr
		} else {
			serveURL = "http://" + addr
		}
	}
	out := &contract.ServerInfoResponse{}
	out.Body = contract.ServerInfo{
		Version: d.Version,
		OS:      runtime.GOOS,
		Pid:     int64(os.Getpid()),
		Paths:   contract.ServerInfoPaths{Tmp: uploads},
		URLs:    []string{serveURL},
	}
	if hostname != "" {
		out.Body.Hostname = &hostname
	}
	return out, nil
}

// flagGet answers GET /api/experimental/flag with active feature flags.
func (d Deps) flagGet(in any) (any, error) {
	dir, err := d.resolve(requestedDirectory(in))
	if err != nil {
		return nil, err
	}
	flags := map[string]bool{"todo": true}
	if mode := agentConfig().CodeMode.NormalizedMode(); mode != "off" {
		flags["codemode_vm"] = true
		if mode == "full" {
			flags["full_codemode"] = true
		}
	}
	out := &contract.ExperimentalFlagGetResponse{}
	out.Body = contract.ExperimentalFlagGetResponseBody{
		Data:     flags,
		Location: contract.LocationPublicRef{Directory: contract.AbsolutePath(dir)},
	}
	return out, nil
}

// agentList returns the primary agents — Build and Plan — alongside configured
// agents in config.yaml (coexisting with teams, prewalk, and plan mode). Plan
// is listed first when the deployment starts new sessions in Plan mode so the
// composer's default draft picks it.
func (d Deps) agentList(in any) (any, error) {
	dir, err := d.resolve(requestedDirectory(in))
	if err != nil {
		return nil, err
	}
	agents := make([]contract.AgentInfo, 0, 2+len(utils.Current().Agent.Agents))
	if agentConfig().PlanMode.Enabled {
		agents = append(agents, planAgent(), defaultAgent())
	} else {
		agents = append(agents, defaultAgent(), planAgent())
	}
	configured := utils.Current().Agent.Agents
	if len(configured) > 0 {
		names := make([]string, 0, len(configured))
		for name := range configured {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			trimmed := strings.TrimSpace(name)
			if trimmed == "" || trimmed == string(defaultAgent().ID) || planmode.Active(trimmed) {
				continue
			}
			entry := configured[name]
			hidden := trimmed == "title" || trimmed == "compaction"
			mode := "primary"
			if hidden {
				mode = "internal"
			}
			info := contract.AgentInfo{
				ID:          contract.AgentID(trimmed),
				Name:        trimmed,
				Mode:        mode,
				Hidden:      hidden,
				Model:       parseModelRefString(entry.Model),
				Permissions: contract.PermissionRuleset{},
				Request: contract.ProviderRequest{
					Body:     map[string]contract.JSONValue{},
					Headers:  map[string]string{},
					Settings: map[string]contract.JSONValue{},
				},
			}
			if desc := strings.TrimSpace(entry.Description); desc != "" {
				info.Description = &desc
			}
			agents = append(agents, info)
		}
	}
	out := &contract.AgentListResponse{}
	out.Body = contract.AgentListResponseBody{
		Data:     agents,
		Location: contract.LocationPublicRef{Directory: contract.AbsolutePath(dir)},
	}
	return out, nil
}

// planAgent is the built-in read-only planning agent. Selecting it turns the
// session's plan phase on; approving the plan records the plan and switches
// back to Build. The Go-side plan surface enforces the read-only contract.
func planAgent() contract.AgentInfo {
	description := "Read-only agent for exploring the codebase and planning work before implementation."
	return contract.AgentInfo{
		ID:          contract.AgentID(planmode.AgentID),
		Name:        "Plan",
		Description: &description,
		Mode:        "primary",
		Hidden:      false,
		Model:       planModelRef(),
		Permissions: contract.PermissionRuleset{
			{Action: "question", Resource: "*", Effect: contract.PermissionEffect("allow")},
			{Action: "edit", Resource: "*", Effect: contract.PermissionEffect("deny")},
		},
		Request: contract.ProviderRequest{
			Body:     map[string]contract.JSONValue{},
			Headers:  map[string]string{},
			Settings: map[string]contract.JSONValue{},
		},
	}
}

// defaultAgent is the one agent this server offers outside plan mode.
//
// pi has no agent modes — an agent is an LLM, tools and a loop — but the
// composer refuses to send while no agent is selected, and a session records
// the agent it runs as. Build executes the normal session loop; Plan is the
// read-only planning phase.
func defaultAgent() contract.AgentInfo {
	description := "Runs the agent loop in this workspace"
	return contract.AgentInfo{
		ID:          contract.AgentID(planmode.BuildAgentID),
		Name:        "Build",
		Description: &description,
		Mode:        "primary",
		Hidden:      false,
		Permissions: contract.PermissionRuleset{},
		Request: contract.ProviderRequest{
			Body:     map[string]contract.JSONValue{},
			Headers:  map[string]string{},
			Settings: map[string]contract.JSONValue{},
		},
	}
}

// resolve turns a requested location into an absolute directory, defaulting to
// the server's own when the request names none.
func (d Deps) resolve(requested string) (string, error) {
	dir := requested
	if dir == "" {
		dir = d.Directory
	}
	if dir == "" {
		// Nothing to name as a directory: the client's location guard carries
		// `location.directory`, and an empty one still tells it this server has no
		// location to retry, instead of an untagged 404 it treats as a fault.
		return "", locationNotFound("", "no location available")
	}
	return dir, nil
}

// requestedDirectory reads the location out of any generated request type. The
// deepObject parameter is flattened to LocationDirectory on every operation, so
// one reflection lookup covers them all.
func requestedDirectory(in any) string {
	if in == nil {
		return ""
	}
	v := reflect.ValueOf(in)
	for v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return ""
		}
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return ""
	}
	f := v.FieldByName("LocationDirectory")
	if f.IsValid() && f.Kind() == reflect.String {
		return f.String()
	}
	return ""
}

// requestedString reads a named string field from any generated request type.
func requestedString(in any, field string) (string, bool) {
	if in == nil {
		return "", false
	}
	v := reflect.ValueOf(in)
	for v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return "", false
		}
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return "", false
	}
	f := v.FieldByName(field)
	if !f.IsValid() || f.Kind() != reflect.String {
		return "", false
	}
	return f.String(), true
}

// humaUnavailable reports a database that was never initialised.
func humaUnavailable() error {
	msg := "database is not initialised"
	svc := "database"
	return &taggedError{
		status:  http.StatusServiceUnavailable,
		message: msg,
		body: contract.ServiceUnavailableErrorEncoded{
			Tag:     "ServiceUnavailableError",
			Message: msg,
			Service: &svc,
		},
	}
}

// humaNotFound answers 404 with a detail the UI can show.
func humaNotFound(detail string) error {
	return huma.Error404NotFound(detail)
}

// taggedError answers a failed lookup with the `_tag` body the UI reads.
//
// humaNotFound builds a generic problem document, which carries no tag, so a
// caller cannot tell one 404 from another. The client's error guards in
// ui/packages/client/src/promise/errors.ts match on `_tag` alone, so a not-found
// that skips it arrives as an unexpected error: it surfaces as a toast, a catalog
// read retries a location that will never exist, and a deleted session is never
// dropped. Huma writes whatever StatusError it is handed, so the error value is
// its own response body.
//
// The body is one of the contract's *Encoded structs, so a field renamed in the
// contract breaks the build here instead of silently changing the wire shape.
type taggedError struct {
	status  int
	body    any
	message string
}

func (e *taggedError) Error() string { return e.message }

func (e *taggedError) GetStatus() int {
	if e.status > 0 {
		return e.status
	}
	return http.StatusNotFound
}

func (e *taggedError) MarshalJSON() ([]byte, error) { return json.Marshal(e.body) }

// sessionNotFound is the answer for a session id this server does not know.
func sessionNotFound(sessionID string) error {
	message := "session not found: " + sessionID
	return &taggedError{
		message: message,
		body: contract.SessionNotFoundErrorEncoded{
			Tag:       "SessionNotFoundError",
			Message:   message,
			SessionID: sessionID,
		},
	}
}

// messageNotFound is the answer for a message id absent from the session.
func messageNotFound(sessionID, messageID string) error {
	message := "message not found: " + messageID
	return &taggedError{
		message: message,
		body: contract.MessageNotFoundErrorEncoded{
			Tag:       "MessageNotFoundError",
			Message:   message,
			MessageID: messageID,
			SessionID: sessionID,
		},
	}
}

// permissionNotFound is the answer for a permission request that is no longer waiting.
func permissionNotFound(requestID string) error {
	message := "permission request not found: " + requestID
	return &taggedError{
		message: message,
		body: contract.PermissionNotFoundErrorEncoded{
			Tag:       "PermissionNotFoundError",
			Message:   message,
			RequestID: requestID,
		},
	}
}

// formNotFound is the answer for a form that is no longer waiting.
func formNotFound(formID string) error {
	message := "form not found: " + formID
	return &taggedError{
		message: message,
		body: contract.FormNotFoundErrorEncoded{
			Tag:     "FormNotFoundError",
			Message: message,
			ID:      formID,
		},
	}
}

// formAlreadySettled is the answer for a form that was answered, cancelled, or
// withdrawn with its turn. The UI settles it silently instead of reporting a
// failure, because another client or the turn's end got there first.
func formAlreadySettled(formID string) error {
	message := "form already settled: " + formID
	return &taggedError{
		status:  http.StatusConflict,
		message: message,
		body: contract.FormAlreadySettledErrorEncoded{
			Tag:     "FormAlreadySettledError",
			Message: message,
			ID:      formID,
		},
	}
}

// locationNotFound is the answer for a directory this server cannot serve.
//
// The client asks `isLocationNotFoundError` before retrying a catalog read, so a
// location that will never resolve has to say so or the read retries forever.
func locationNotFound(directory, detail string) error {
	return &taggedError{
		message: detail,
		body: contract.LocationNotFoundErrorEncoded{
			Tag:      "LocationNotFoundError",
			Message:  detail,
			Location: contract.LocationPublicRef{Directory: contract.AbsolutePath(directory)},
		},
	}
}

// humaBadRequest answers 400 for a request the contract cannot accept.
func humaBadRequest(detail string) error {
	return huma.Error400BadRequest(detail)
}
