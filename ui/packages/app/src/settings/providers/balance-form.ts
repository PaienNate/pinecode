import type { ProviderBalanceConfig } from "@opencode/client/heyapi"

export type BalanceDraft = {
  adapter: ProviderBalanceConfig["adapter"]
  endpoint: string
  userID: string
  unit: string
  quotaPerUnit: string
  token: string
  clear: boolean
}
export function balanceDraft(config?: ProviderBalanceConfig): BalanceDraft {
  return { adapter: config?.adapter ?? "off", endpoint: config?.endpoint ?? "", userID: config?.userID ?? "", unit: config?.unit ?? "quota", quotaPerUnit: String(config?.quotaPerUnit ?? 500000), token: "", clear: false }
}
export function balancePayload(draft: BalanceDraft, submit: boolean): { balance?: ProviderBalanceConfig; balanceToken?: string } {
  if (!submit) return {}
  const balance: ProviderBalanceConfig = { adapter: draft.adapter }
  if (draft.adapter === "newapi") Object.assign(balance, { endpoint: draft.endpoint.trim(), userID: draft.userID.trim(), unit: draft.unit, quotaPerUnit: draft.unit === "quota" ? 1 : Number(draft.quotaPerUnit) })
  return { balance, balanceToken: draft.clear ? "" : draft.token.trim() || undefined }
}
