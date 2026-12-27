export type Tier = {
  minimum: number
  rpm: number
  daily_limit: number
  link_limit: number
  custom_limit: number
  discount?: number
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
  boost?: Boost
}
export type Quote = {
  original_amount: number
  vip_level: number
  discount_rate: number
  vip_discount_rate: number
  upgrade_credit: number
  from_entitlement_id: number
  payable_amount: number
  used_traffic: number
  used_requests: number
  new_traffic_remain: number
  new_request_remain: number
}
export type Product = {
  id: number
  kind: 'subscription' | 'pack'
  name: string
  description: string
  badge: string
  highlight: boolean
  enabled: boolean
  sort: number
  price_cents: number
  currency: string
  validity_days: number
  traffic_bytes: number
  extra_daily: number
  extra_total: number
  boost_rpm: number
  boost_links: number
  boost_custom: number
  rank: number
  vip_discount: boolean
}
export type Offer = Product & Quote
export type Channel = {
  id: number
  name: string
  api_base: string
  pid: string
  secret?: string
  secret_set?: boolean
  method: 'alipay' | 'wxpay' | 'usdt'
  icon: string
  label: string
  enabled: boolean
  sort: number
  timeout_minutes: number
  checkout_mode?: 'auto' | 'mapi' | 'submit'
}
export type Entitlement = {
  id: number
  uid: number
  kind: string
  name: string
  expires_at: string | null
  traffic_total: number
  traffic_used: number
  extra_daily: number
  extra_total: number
  total_used: number
  boost_rpm: number
  boost_links: number
  boost_custom: number
  revoked: boolean
}
export type Boost = {
  enabled: boolean
  traffic_remaining: number | null
  traffic_used: number
  free_traffic_bytes: number
  free_remaining: number | null
  request_remaining: number
  boost_rpm: number
  boost_links: number
  boost_custom: number
  expires_at: string | null
  items: Entitlement[]
}
export type PayOrder = {
  id: number
  out_trade_no: string
  uid: number
  status: string
  original_amount: number
  vip_level: number
  discount_rate: number
  vip_discount_rate: number
  upgrade_credit: number
  from_entitlement_id: number
  upgrade_fallback: boolean
  payable_amount: number
  currency: string
  product_name: string
  product_kind: string
  created_at: string
  expires_at: string
}
export type BillingCatalog = {
  enabled: boolean
  products: Offer[]
  channels: Channel[]
  boost: Boost
  membership: Membership | null
}
export type BillingSettings = {
  order_ttl_seconds: number
  order_ttl_minutes: number
  max_request_bytes: number
  free_traffic_bytes: number
}
export const yuan = (cents: number, currency = 'CNY') =>
  (currency === 'CNY' ? '¥' : currency + ' ') + (cents / 100).toFixed(2)
export const bytes = (n: number) => {
  if (n >= 1 << 30) return (n / (1 << 30)).toFixed(2) + ' GB'
  if (n >= 1 << 20) return (n / (1 << 20)).toFixed(1) + ' MB'
  if (n >= 1 << 10) return (n / (1 << 10)).toFixed(0) + ' KB'
  return n + ' B'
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
export async function api<T>(path: string, data?: unknown, method?: 'GET' | 'POST' | 'DELETE'): Promise<T> {
  const verb = method ?? (data === undefined ? 'GET' : 'POST')
  const response = await fetch('/api/' + path, {
    method: verb,
    headers: { 'Content-Type': 'application/json', 'X-UriExpress': '1' },
    body: verb === 'GET' ? undefined : JSON.stringify(data ?? {}),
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
