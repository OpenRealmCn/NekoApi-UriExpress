import { useEffect, useState } from 'react'
import {
  Alert,
  Button,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  TextField,
  ToggleButton,
  ToggleButtonGroup,
} from '@mui/material'
import Add from '@mui/icons-material/AddRounded'
import Copy from '@mui/icons-material/ContentCopyRounded'
import Check from '@mui/icons-material/CheckRounded'
import { api, date, Failure, limit, type AccessLink, type Config, type Me, type Profile } from './api'

type Edit = { action: 'create' } | { action: 'reset' | 'delete'; link: AccessLink }
type Props = {
  cfg: Config
  profile: Profile
  update: (data: Me) => void
  fail: (error: Error) => void
}
const namePattern = /^[a-z0-9][a-z0-9-]{1,22}[a-z0-9]$/
const reserved = ['admin', 'api', 'assets', 'dashboard', 'docs', 'healthz', 'internal']

function cooldown(hours: number) {
  const seconds = Math.round(hours * 3600)
  if (seconds % 3600 === 0) return `${seconds / 3600} 小时`
  if (seconds % 60 === 0) return `${seconds / 60} 分钟`
  return `${seconds} 秒`
}

export default function Links({ cfg, profile: p, update, fail }: Props) {
  const [edit, setEdit] = useState<Edit>()
  const [custom, setCustom] = useState(false)
  const [prefix, setPrefix] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const [copied, setCopied] = useState('')
  const m = p.membership
  const customCount = p.links.filter((l) => l.custom).length
  const original = edit && edit.action !== 'create' ? edit.link : null
  const canCustomize = !!m && customCount - (original?.custom ? 1 : 0) < m.custom_limit
  const named = custom && canCustomize
  const badName = !namePattern.test(prefix) || reserved.includes(prefix) || prefix === original?.route
  const url = (route: string) => `${cfg.public_url}/${route}/`
  useEffect(() => {
    if (!copied) return
    const timer = setTimeout(() => setCopied(''), 2200)
    return () => clearTimeout(timer)
  }, [copied])

  function open(next: Edit, useName = false) {
    setCustom(useName)
    setPrefix('')
    setError('')
    setNotice('')
    setEdit(next)
  }

  async function submit() {
    if (!edit || busy) return
    const { action } = edit
    setBusy(true)
    setError('')
    try {
      const endpoint = { create: 'links', reset: 'reset', delete: 'links/delete' }[action]
      const result = await api<Me>('user/' + endpoint, {
        route: original?.route,
        prefix: named && action !== 'delete' ? prefix : '',
      })
      update(result)
      setNotice(
        {
          create: '新链接已生成。',
          reset: '旧链接已失效，请更新对应客户端的 Base URL。',
          delete: '已删除链接。',
        }[action],
      )
      setEdit(undefined)
    } catch (e) {
      if (e instanceof Failure && e.status === 401) fail(e)
      else setError((e as Error).message)
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="links">
      {m && (
        <div className="row link-toolbar">
          <span className="link-usage">
            链接 {p.links.length} / {m.link_limit}　自定义前缀 {customCount} / {m.custom_limit}
          </span>
          <Button
            variant="outlined"
            startIcon={<Add />}
            disabled={p.links.length >= m.link_limit}
            onClick={() => open({ action: 'create' })}
          >
            新增链接
          </Button>
        </div>
      )}
      {p.path_usage
        ?.filter((u) => u.rpm > 0 || u.daily_limit > 0)
        .map((usage) => (
          <p key={usage.path} className="link-usage">
            <code>{usage.path}</code> 已用 · 本分钟 {usage.minute_used} / {limit(usage.rpm)}　今日{' '}
            {usage.daily_used} / {limit(usage.daily_limit)}
          </p>
        ))}
      {notice && (
        <Alert severity="success" onClose={() => setNotice('')}>
          {notice}
        </Alert>
      )}
      {p.links.map((link, i) => {
        const address = link.base_url
        const waiting = !!link.next_reset && Date.parse(link.next_reset) > Date.now()
        const item = { action: 'reset', link } as const
        return (
          <div className="link-item" key={link.route}>
            <div className="row">
              <strong>{link.custom ? <code>/{link.route}</code> : `随机链接 ${i + 1}`}</strong>
              {!link.active && <span className="state">超出名额 · 已暂停</span>}
            </div>
            <div className="copybox">
              <code>
                {address.slice(0, -link.route.length - 1)}
                <wbr />
                {link.route}/
              </code>
              <Button
                disabled={!link.active}
                startIcon={copied === address ? <Check /> : <Copy />}
                onClick={async () => {
                  try {
                    await navigator.clipboard.writeText(address)
                    setCopied(address)
                  } catch {
                    fail(new Error('自动复制失败，请选中地址手动复制。'))
                  }
                }}
              >
                {copied === address ? '已复制' : '复制'}
              </Button>
            </div>
            {m && (
              <>
                <div className="link-actions">
                  <Button size="small" disabled={waiting} onClick={() => open(item, link.custom)}>
                    重置链接
                  </Button>
                  {!link.custom && customCount < m.custom_limit && (
                    <Button size="small" disabled={waiting} onClick={() => open(item, true)}>
                      自定义前缀
                    </Button>
                  )}
                  {p.links.length > 1 && (
                    <Button color="error" size="small" onClick={() => open({ action: 'delete', link })}>
                      删除
                    </Button>
                  )}
                </div>
                {waiting && <p className="link-usage">{date(link.next_reset!)} 后可再次重置</p>}
              </>
            )}
          </div>
        )
      })}
      {!m && <p>使用有账户额度查询权限的密钥登录，即可管理链接。</p>}
      <Button href="/docs">接入指南</Button>
      <Dialog open={!!edit} fullWidth maxWidth="xs" onClose={() => !busy && setEdit(undefined)}>
        <DialogTitle>
          {edit?.action === 'create' ? '新增链接' : edit?.action === 'delete' ? '删除链接？' : '重置链接？'}
        </DialogTitle>
        <DialogContent>
          {original && <p className="link-preview">{url(original.route)}</p>}
          {edit?.action !== 'create' && <p>这条链接下的所有转发路径将立即失效，其他链接不受影响。</p>}
          {edit?.action !== 'delete' && (
            <>
              {canCustomize && (
                <ToggleButtonGroup
                  size="small"
                  value={named ? 'named' : 'random'}
                  exclusive
                  aria-label="链接类型"
                  sx={{ my: 2 }}
                  onChange={(_, value) => value && setCustom(value === 'named')}
                >
                  <ToggleButton value="random">随机生成</ToggleButton>
                  <ToggleButton value="named">自定义前缀</ToggleButton>
                </ToggleButtonGroup>
              )}
              {named && (
                <TextField
                  autoFocus
                  className="prefix-field"
                  label="专属前缀"
                  placeholder="myapp"
                  autoComplete="off"
                  value={prefix}
                  onChange={(e) => setPrefix(e.target.value.trim().toLowerCase())}
                  error={!!prefix && badName}
                  slotProps={{ htmlInput: { maxLength: 24 } }}
                  helperText={
                    prefix === original?.route
                      ? '重置时请换一个新名称。'
                      : reserved.includes(prefix)
                        ? '该名称为站点保留路径。'
                        : '3–24 位小写字母、数字或中划线，首尾须为字母或数字。'
                  }
                />
              )}
              <p className="link-preview">{url(named ? prefix || 'myapp' : '〈随机路径〉')}</p>
              {original && cfg.cooldown_hours > 0 && (
                <p>重置后需间隔 {cooldown(cfg.cooldown_hours)} 才能再次更换。</p>
              )}
            </>
          )}
          {error && <Alert severity="error">{error}</Alert>}
        </DialogContent>
        <DialogActions>
          <Button disabled={busy} onClick={() => setEdit(undefined)}>
            取消
          </Button>
          <Button
            variant="contained"
            color={edit?.action === 'delete' ? 'error' : 'primary'}
            disabled={busy || (named && badName)}
            onClick={submit}
          >
            {edit?.action === 'create' ? '生成链接' : edit?.action === 'delete' ? '确认删除' : '确认重置'}
          </Button>
        </DialogActions>
      </Dialog>
    </div>
  )
}
