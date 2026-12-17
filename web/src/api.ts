export type Tier = {
  minimum: number
  rpm: number
  daily_limit: number
  link_limit: number
  custom_limit: number
}
export type ForwardRule = {
  path: '/v1' | '/v2' | '/api'
  enabled: boolean
  rpm: number
  daily_limit: number
}
export type PublicEndpoints = {
  enabled: boolean
  paths: string[]
  rpm_per_ip: number
  cache_seconds: number
  balance_exempt: boolean
}
export type AccessLink = {
  route: string
  base_url: string
  custom: boolean
  active: boolean
  next_reset: string | null
}
export type Activation = { model: string; challenge: string }
export type Branding = {
  name: string
  logo: string
  announcement: string
  color: string
}
export type Membership = Tier & {
  level: number
  next: Tier | null
  minute_used: number
  daily_used: number
  daily_remaining: number | null
  resets_at: string
}
export type Config = {
  branding: Branding
  revision: number
  tiers: Tier[]
  forwarding: ForwardRule[]
  public_paths: string[]
  balance_exempt: boolean
  read_rpm_per_ip: number
  minimum: number
  unit: number
  public_url: string
  cooldown_hours: number
  session_minutes: number
}
export type Settings = {
  branding: Branding
  secure_cookies: boolean
  trusted_proxies: string[]
  public_url: string
  newapi_url: string
  accelerated_url: string
  unit: number
  cooldown_seconds: number
  session_seconds: number
  cache_seconds: number
  timeout_ms: number
  retention: number
  tiers: Tier[]
  forwarding: ForwardRule[]
  public_endpoints: PublicEndpoints
}
export type SettingsInfo = {
  trusted_upstreams: Pick<Settings, 'newapi_url' | 'accelerated_url'>[]
  internal_http_origin: string
  public_catalog: { path: string; label: string }[]
  revision: number
  custom: boolean
  values: Settings
  defaults: Settings
}
export type Profile = {
  uid: number
  used: number | null
  balance?: { token: number | null; unlimited: boolean; account?: number; checked_at: string }
  eligible: boolean
  base_url: string
  links: AccessLink[]
  path_usage?: (ForwardRule & { minute_used: number; daily_used: number })[]
  granted: boolean
  blocked: boolean
  rpm: number | null
  membership: Membership | null
  updated_at: string
  next_reset: string | null
}
export type Stats = { total: number; passed: number; latency: number }
export type Me = { profile: Profile; stats: Stats | null }
export type Overview = {
  stats: Stats
  total: number
  blocked: number
  rpm: number
  newapi_url: string
  accelerated_url: string
  retention: number
  cache_seconds: number
}
export class Failure extends Error {
  constructor(
    public status: number,
    message: string,
    public activation?: Activation,
  ) {
    super(message)
  }
}
export async function api<T>(path: string, data?: unknown): Promise<T> {
  const response = await fetch('/api/' + path, {
    method: data === undefined ? 'GET' : 'POST',
    headers: { 'Content-Type': 'application/json', 'X-UriExpress': '1' },
    body: JSON.stringify(data),
    cache: 'no-store',
  }).catch(() => {
    throw new Failure(0, '网络连接失败，请检查网络后重试。')
  })
  if (response.status === 204) return undefined as T
  const json = await response.json().catch(() => null)
  if (!response.ok || !json)
    throw new Failure(response.status, json?.message || '服务暂时不可用，请稍后重试', json?.activation)
  return json
}
export const money = (n: number) => '$' + n.toLocaleString('en-US', { maximumFractionDigits: 6 })
export const date = (s: string) => new Date(s).toLocaleString('zh-CN', { hour12: false })
export const limit = (n: number) => (n === 0 ? '不限' : n.toLocaleString('zh-CN'))
