export type Config = {
  minimum: number
  unit: number
  public_url: string
  cooldown_hours: number
  session_minutes: number
}
export type Profile = {
  uid: number
  used: number | null
  eligible: boolean
  base_url: string
  granted: boolean
  blocked: boolean
  rpm: number | null
  updated_at: string
  next_reset: string | null
}
export type Stats = { total: number; passed: number; latency: number }
export type Me = { profile: Profile; stats: Stats }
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
  if (!response.ok || !json) throw new Failure(response.status, json?.message || '服务暂时不可用，请稍后重试')
  return json
}
export const money = (n: number) => '$' + n.toLocaleString('en-US', { maximumFractionDigits: 6 })
export const date = (s: string) => new Date(s).toLocaleString('zh-CN', { hour12: false })
