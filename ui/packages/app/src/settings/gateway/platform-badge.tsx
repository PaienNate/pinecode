import type { Component } from "solid-js"

export type GatewayPlatformKind = "feishu" | "dingtalk" | "qqbot"

const MONOGRAMS: Record<GatewayPlatformKind, string> = {
  feishu: "飞",
  dingtalk: "钉",
  qqbot: "QQ",
}

export const GatewayPlatformAvatar: Component<{ platform: string }> = (props) => {
  const kind = (): GatewayPlatformKind => {
    if (props.platform === "dingtalk" || props.platform === "qqbot") return props.platform
    return "feishu"
  }
  return (
    <span class="gateway-avatar" data-platform={kind()} aria-hidden="true">
      {MONOGRAMS[kind()]}
    </span>
  )
}
