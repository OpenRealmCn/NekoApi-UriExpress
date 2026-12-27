import { useEffect, useState } from 'react'
import {
  Alert,
  Button,
  CircularProgress,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  FormControlLabel,
  Paper,
  Switch,
  TextField,
} from '@mui/material'
import Add from '@mui/icons-material/AddRounded'
import { api, Failure, type Settings, type SettingsInfo, type Tier } from './api'
import BrandEditor from './BrandEditor'
import ReadSettings from './ReadSettings'

const sites = [
  ['public_url', '对外地址', '用于生成专属地址，不含路径'],
  ['newapi_url', 'New API 站点', '用于验证账户和查询消费'],
  ['accelerated_url', '加速上游', '请保留末尾的 /v1。网关会按请求自动切换到 /v2 或 /api。'],
] as const
function directHint(key: (typeof sites)[number][0], value: string, allowed: string) {
  if (key === 'public_url' || !value.startsWith('http://')) return ''
  const suffix = key === 'accelerated_url' ? '/v1' : ''
  const origin = suffix && value.endsWith(suffix) ? value.slice(0, -suffix.length) : value
  if (
    !/^http:\/\/[a-z0-9][a-z0-9_-]{0,62}:[1-9]\d{0,4}$/i.test(origin) ||
    origin.startsWith('http://localhost:')
  )
    return ''
  if (!allowed) return '尚未启用容器直连。请先在服务器上配置内网地址。'
  return value === allowed + suffix ? '' : `当前允许的直连地址：${allowed}${suffix}`
}
const limits = [
  ['unit', '每美元对应额度', 1, 1e12],
  ['cooldown_seconds', '单条链接重置间隔（秒）', 0, 31536000],
  ['session_seconds', '新会话有效期（秒）', 60, 86400],
  ['cache_seconds', '账户归属缓存（秒）', 0, 300],
  ['timeout_ms', 'New API 超时（毫秒）', 1000, 25000],
  ['retention', '日志保留天数', 1, 3650],
] as const
const fields = [
  ['minimum', '最低累计消费（美元）', Number.MAX_SAFE_INTEGER],
  ['rpm', '每分钟请求上限', 1000000],
  ['daily_limit', '每日请求上限', 1e10],
  ['link_limit', '链接总数', 50],
  ['custom_limit', '自定义前缀名额', 50],
  ['discount', '加量减免%', 99],
] as const

type Props = { revision: number; onExpired: (e: Error) => void }

export default function SettingsPanel({ revision, onExpired }: Props) {
  const [info, setInfo] = useState<SettingsInfo>()
  const [draft, setDraft] = useState<Settings>()
  const [busy, setBusy] = useState(false)
  const [uploading, setUploading] = useState(false)
  const [error, setError] = useState('')
  const [message, setMessage] = useState('')
  const [restore, setRestore] = useState(false)
  const [password, setPassword] = useState('')
  const [reload, setReload] = useState(0)
  const dirty = !!info && JSON.stringify(draft) !== JSON.stringify(info.values)
  const stale = !!info && revision > info.revision

  const accept = (data: SettingsInfo) => {
    setInfo(data)
    setDraft({ ...data.values, tiers: data.values.tiers.map((tier) => ({ ...tier, discount: tier.discount ?? 0 })) })
    setError('')
    setPassword('')
    setRestore(false)
  }
  const fail = (e: Error) => {
    if (e instanceof Failure && e.status === 401) onExpired(e)
    else setError(e.message)
  }
  useEffect(() => {
    if (dirty || busy || uploading || (info && !stale)) return
    let live = true
    api<SettingsInfo>('admin/settings')
      .then((data) => {
        if (live) accept(data)
      })
      .catch((e) => {
        if (live) fail(e)
      })
    return () => {
      live = false
    }
  }, [stale, dirty, busy, uploading, reload])

  function resetDraft() {
    setInfo(undefined)
    setDraft(undefined)
    setError('')
    setMessage('')
    setReload((n) => n + 1)
  }
  if (!info || !draft) {
    return error ? (
      <Alert severity="error" action={<Button onClick={resetDraft}>重试</Button>}>
        {error}
      </Alert>
    ) : (
      <CircularProgress />
    )
  }
  const needsPassword = (values: Settings) =>
    sites.some(([key]) => values[key] !== info.values[key]) ||
    JSON.stringify(values.forwarding) !== JSON.stringify(info.values.forwarding) ||
    JSON.stringify(values.public_endpoints) !== JSON.stringify(info.values.public_endpoints) ||
    values.secure_cookies !== info.values.secure_cookies ||
    values.trusted_proxies.join('\n') !== info.values.trusted_proxies.join('\n')
  const directHints = sites.map(([key]) => directHint(key, draft[key], info.internal_http_origin))
  const approved = info.trusted_upstreams.some(
    (pair) => pair.newapi_url === draft.newapi_url && pair.accelerated_url === draft.accelerated_url,
  )
  const edit = (fields: Partial<Settings>) => {
    setDraft({ ...draft, ...fields })
    setMessage('')
    setError('')
  }
  const editTier = (i: number, field: keyof Tier, value: number) =>
    edit({ tiers: draft.tiers.map((t, j) => (j === i ? { ...t, [field]: value } : t)) })
  const editPath = (index: number, patch: Partial<Settings['forwarding'][number]>) =>
    edit({ forwarding: draft.forwarding.map((rule, i) => (i === index ? { ...rule, ...patch } : rule)) })
  const hasPaths = draft.forwarding.some((rule) => rule.enabled)
  const validRoutes = hasPaths && (!draft.public_endpoints.enabled || draft.public_endpoints.paths.length > 0)
  const save = async (reset: boolean) => {
    setBusy(true)
    setError('')
    setMessage('')
    try {
      const data = await api<SettingsInfo>('admin/settings', {
        revision: info.revision,
        ...(reset ? { restore: true } : { values: draft }),
        ...(needsPassword(reset ? info.defaults : draft) && { password }),
      })
      accept(data)
      setMessage(reset ? '已恢复文件配置。' : '设置已保存，新请求将使用最新规则。')
    } catch (e) {
      fail(e as Error)
    } finally {
      setBusy(false)
      setPassword('')
    }
  }
  const passwordField = (
    <TextField
      label="当前管理员密码"
      required
      type="password"
      value={password}
      autoComplete="current-password"
      helperText="更改站点或安全设置时需要验证管理员身份。"
      onChange={(e) => setPassword(e.target.value)}
    />
  )
  return (
    <form
      className="settings"
      onSubmit={(e) => {
        e.preventDefault()
        if (dirty && validRoutes && approved && !busy && !uploading && !stale) save(false)
      }}
    >
      <fieldset disabled={busy}>
        <BrandEditor
          brand={draft.branding}
          uploading={uploading}
          setUploading={setUploading}
          edit={(patch) => {
            setDraft((current) => current && { ...current, branding: { ...current.branding, ...patch } })
            setMessage('')
            setError('')
          }}
        />
        <Paper className="card" elevation={0}>
          <div className="row">
            <h3>会员等级</h3>
            <Button
              variant="outlined"
              startIcon={<Add />}
              disabled={draft.tiers.length >= 20}
              onClick={() => {
                const last = draft.tiers[draft.tiers.length - 1]
                edit({ tiers: [...draft.tiers, { ...last, minimum: NaN }] })
              }}
            >
              添加等级
            </Button>
          </div>
          <p>
            VIP 1 的消费门槛即开通条件。各档门槛须逐级提高，请求上限填 0 表示不限。每个账户可有 1–50
            条链接，自定义前缀计入总数。
          </p>
          {draft.tiers.map((tier, i) => (
            <div className="tier-edit" role="group" aria-label={`VIP ${i + 1}`} key={i}>
              <span className="vip">VIP {i + 1}</span>
              {fields.map(([key, label, max]) => (
                <TextField
                  key={key}
                  size="small"
                  type="number"
                  required
                  label={label}
                  value={Number.isNaN(tier[key]) ? '' : tier[key]}
                  error={key === 'custom_limit' && tier.custom_limit > tier.link_limit}
                  slotProps={{
                    htmlInput: {
                      min: key === 'link_limit' ? 1 : 0,
                      max: key === 'custom_limit' ? tier.link_limit : max,
                      step: 1,
                    },
                  }}
                  onChange={(e) => editTier(i, key, (e.target as HTMLInputElement).valueAsNumber)}
                />
              ))}
              {i > 0 && (
                <Button
                  color="error"
                  aria-label={`移除 VIP ${i + 1}`}
                  onClick={() => edit({ tiers: draft.tiers.filter((_, j) => j !== i) })}
                >
                  移除
                </Button>
              )}
            </div>
          ))}
          <p>调低名额时按创建顺序保留可用链接，超出的链接暂停使用。恢复名额后可继续使用原地址。</p>
        </Paper>
        <Paper className="card" elevation={0}>
          <h3>转发路径</h3>
          <p>
            每条链接都支持已开启的路径。客户端省略版本号时，网关会为常用模型接口补上已开启的版本，
            优先使用 <code>/v1</code>，其次是 <code>/v2</code>。
          </p>
          <p>
            每条路径按账户独立计数，适用于所有等级。填 0 表示该项不限，账户仍受 VIP 总额度或单独设置的 RPM
            限制。
          </p>
          {draft.forwarding.map((rule, i) => (
            <div className="path-edit" role="group" aria-label={rule.path} key={rule.path}>
              <FormControlLabel
                label={<code>{rule.path}</code>}
                control={
                  <Switch checked={rule.enabled} onChange={(_, enabled) => editPath(i, { enabled })} />
                }
              />
              {(['rpm', 'daily_limit'] as const).map((name) => (
                <TextField
                  key={name}
                  type="number"
                  size="small"
                  label={name === 'rpm' ? '每账户每分钟上限' : '每账户每日上限'}
                  value={Number.isNaN(rule[name]) ? '' : rule[name]}
                  required
                  slotProps={{ htmlInput: { min: 0, max: name === 'rpm' ? 1000000 : 1e10, step: 1 } }}
                  onChange={(e) => editPath(i, { [name]: (e.target as HTMLInputElement).valueAsNumber })}
                />
              ))}
            </div>
          ))}
          {!hasPaths && <Alert severity="error">请至少启用一条转发路径。</Alert>}
          <p>
            开启 <code>/api</code> 后，<code>/myapp/api/…</code> 会转发到上游的 <code>/api/…</code>。
            除下方开放的匿名查询外，网关会校验密钥归属，具体操作权限由上游判断。本站管理接口不受影响。
          </p>
        </Paper>
        <ReadSettings
          config={draft.public_endpoints}
          catalog={info.public_catalog}
          apiEnabled={draft.forwarding.some((rule) => rule.path === '/api' && rule.enabled)}
          onChange={(public_endpoints) => edit({ public_endpoints })}
        />
        <Paper className="card" elevation={0}>
          <h3>站点与线路</h3>
          <p>请确保查询和转发使用同一套 New API 账户。保存后，已有连接可继续使用，新请求切换到新地址。</p>
          {!approved && !directHints.some(Boolean) && (
            <Alert severity="warning">
              此地址组合尚未获准接收密钥。请先在部署配置的 trusted_upstreams 中登记。
            </Alert>
          )}
          {info.internal_http_origin ? (
            <div className="row origin-shortcut">
              <span>
                可用内网地址：<code>{info.internal_http_origin}</code>
              </span>
              <div className="settings-actions">
                <Button onClick={() => edit({ accelerated_url: info.internal_http_origin + '/v1' })}>
                  仅转发走内网
                </Button>
                <Button
                  onClick={() =>
                    edit({
                      newapi_url: info.internal_http_origin,
                      accelerated_url: info.internal_http_origin + '/v1',
                    })
                  }
                >
                  查询和转发都走内网
                </Button>
              </div>
            </div>
          ) : (
            directHints.some(Boolean) && (
              <Alert severity="info" sx={{ mt: 2 }}>
                在 config.yaml 顶层设置 internal_http_origin，格式为 http://容器名:端口，不含 /v1。 使用
                Docker Compose 时，在 .env 中将 NEWAPI_NETWORK 设为与 New API 共用的网络名， 重建 app 和
                gateway 后刷新本页。无需恢复文件配置。
              </Alert>
            )
          )}
          <div className="settings-grid">
            {sites.map(([key, label, hint], index) => (
              <TextField
                key={key}
                label={label}
                required
                type="url"
                value={draft[key]}
                error={Boolean(directHints[index])}
                helperText={directHints[index] || hint}
                onChange={(e) => edit({ [key]: e.target.value.trim() })}
              />
            ))}
          </div>
        </Paper>
        <Paper className="card" elevation={0}>
          <h3>用量与会话</h3>
          <div className="settings-grid">
            {limits.map(([key, label, min, max]) => (
              <TextField
                key={key}
                type="number"
                required
                label={label}
                value={Number.isNaN(draft[key]) ? '' : draft[key]}
                slotProps={{ htmlInput: { min, max, step: 1 } }}
                onChange={(e) => edit({ [key]: (e.target as HTMLInputElement).valueAsNumber })}
              />
            ))}
          </div>
        </Paper>
        <Paper className="card" elevation={0}>
          <h3>会话安全与代理</h3>
          <p>
            Cookie 策略在下次登录时生效。可信代理列表仅用于独立运行的应用；Compose
            网关的上一跳由部署配置管理。
          </p>
          <div className="settings-grid">
            <FormControlLabel
              label="仅通过 HTTPS 发送 Cookie"
              control={
                <Switch
                  checked={draft.secure_cookies}
                  onChange={(_, checked) => edit({ secure_cookies: checked })}
                />
              }
            />
            <TextField
              label="可信代理"
              multiline
              minRows={3}
              value={draft.trusted_proxies.join('\n')}
              helperText="每行一个 IP 或 CIDR 网段，留空表示不信任代理。"
              onChange={(e) => edit({ trusted_proxies: e.target.value ? e.target.value.split('\n') : [] })}
            />
            {needsPassword(draft) && !restore && passwordField}
          </div>
        </Paper>
      </fieldset>
      <Paper className="settings-bar" elevation={0}>
        {stale && <Alert severity="warning">有更新的配置。请重新加载后再编辑，未保存的修改将被放弃。</Alert>}
        {error && !restore && <Alert severity="error">{error}</Alert>}
        {message && (
          <Alert className="settings-notice" severity="success">
            {message}
          </Alert>
        )}
        <div className="row">
          <span>
            {info.custom ? '后台配置' : '文件配置'} · 版本 {info.revision}
            {dirty && ' · 有未保存的修改'}
          </span>
          <div className="settings-actions">
            <Button
              color="inherit"
              disabled={!info.custom || busy || uploading || stale}
              onClick={() => {
                setRestore(true)
                setError('')
                setPassword('')
              }}
            >
              恢复文件配置
            </Button>
            <Button onClick={resetDraft} disabled={busy || uploading}>
              {stale ? '重新加载' : '撤销修改'}
            </Button>
            <Button
              variant="contained"
              type="submit"
              disabled={!dirty || !validRoutes || !approved || busy || uploading || stale}
            >
              {busy ? '正在保存…' : '保存并应用'}
            </Button>
          </div>
        </div>
      </Paper>
      <Dialog open={restore} onClose={() => !busy && setRestore(false)}>
        <DialogTitle>恢复文件配置？</DialogTitle>
        <DialogContent>
          <p>
            将改用当前部署文件中的 {info.defaults.tiers.length}{' '}
            个等级及站点设置。此操作会替换已保存的后台配置和当前草稿，保留已用次数。
          </p>
          {needsPassword(info.defaults) && <div style={{ marginTop: 20 }}>{passwordField}</div>}
          {error && <Alert severity="error">{error}</Alert>}
        </DialogContent>
        <DialogActions>
          <Button
            disabled={busy}
            onClick={() => {
              setRestore(false)
              setPassword('')
              setError('')
            }}
          >
            取消
          </Button>
          <Button variant="contained" disabled={busy || stale} onClick={() => save(true)}>
            确认恢复
          </Button>
        </DialogActions>
      </Dialog>
    </form>
  )
}
