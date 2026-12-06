import { useDialog } from "@opencode/ui/context/dialog"
import { ServerConnection } from "@/runtime/server/registry"
import { isServerUnauthorized } from "@/runtime/server/health-machine"
import { useGlobal } from "@/runtime/server/runtime"
import { useSettingsSurface } from "@/settings/surface"
import type { LocalProject } from "@/shell/state/layout"
import { createProjectSessionActions } from "@/shell/tabs/project-sessions"
import { useRevealProject } from "./reveal"

export function createProjectActions() {
  const dialog = useDialog()

  const settings = useSettingsSurface()

  const global = useGlobal()

  const sessions = createProjectSessionActions()

  const revealProject = useRevealProject()

  function editServer(conn: ServerConnection.Http, onSave?: (saved: ServerConnection.Http) => void) {
    void import("@/servers/connect/dialog").then(({ DialogServer }) => {
      void dialog.show(() => <DialogServer mode="edit" server={conn} onSave={onSave} />)
    })
  }

  // Resume the requested action with the saved connection after an expired HTTP pairing or plugin sign-in.
  function authenticate(conn: ServerConnection.Any, onConnected?: (conn: ServerConnection.Any) => void) {
    if (conn.type !== "http" || !isServerUnauthorized(global.servers.health[ServerConnection.key(conn)]))
      return ServerConnection.authenticate(conn, () => onConnected?.(conn))
    editServer(conn, onConnected)

    return true
  }

  const directories = (project: LocalProject) => [project.worktree, ...(project.sandboxes ?? [])]

  return {
    authenticate,
    editServer,
    openNewSession(conn: ServerConnection.Any, directory: string) {
      if (authenticate(conn, (next) => sessions.openProjectNewSession(next, directory))) return
      sessions.openProjectNewSession(conn, directory)
    },
    edit(conn: ServerConnection.Any, project: LocalProject) {
      settings.openProject({ server: ServerConnection.key(conn), project: project.worktree })
    },
    hasUnread(conn: ServerConnection.Any, project: LocalProject) {
      const notification = global.serverCtx(ServerConnection.key(conn))?.notification

      return !!notification && directories(project).some((directory) => notification.project.hasUnread(directory))
    },
    clearNotifications(conn: ServerConnection.Any, project: LocalProject) {
      const notification = global.serverCtx(ServerConnection.key(conn))?.notification

      directories(project).forEach((directory) => notification?.project.markViewed(directory))
    },
    hide: (conn: ServerConnection.Any, project: LocalProject) =>
      global.serverCtx(ServerConnection.key(conn))?.projects.hide(project),
    canReveal: revealProject.available,
    reveal: (conn: ServerConnection.Any, project: LocalProject) => revealProject.reveal(conn, project),
  }
}
