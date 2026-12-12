import type en from "./en"

const zh: Record<keyof typeof en, string> = {
  title: "终端",
  toggle: "切换终端面板",
  new: "新建终端",
  close: "关闭终端",
  clear: "清屏",
  reconnect: "重新连接",
  search: "在终端中查找",
  searchPlaceholder: "查找终端输出...",
  searchNext: "下一个匹配",
  searchPrevious: "上一个匹配",
  renamePlaceholder: "终端名称",
  connecting: "连接中...",
  connected: "已连接",
  disconnected: "已断开",
  exited: "已退出 ({{code}})",
  empty: "当前工作区暂无运行中的终端。",
  createFailed: "启动终端失败",
  restoreAvailable: "检测到上次运行保存的 {{count}} 个终端标签页。",
  restoreAction: "一键恢复",
  restoreDismiss: "忽略",
}

export default zh
