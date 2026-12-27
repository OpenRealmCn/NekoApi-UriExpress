import { useEffect, useRef, useState } from 'react'
import {
  Alert,
  Button,
  CircularProgress,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  Paper,
  Tab,
  Tabs,
  TextField,
} from '@mui/material'
import { DataGrid, type GridColDef } from '@mui/x-data-grid'
import { zhCN } from '@mui/x-data-grid/locales'
import { api, date, Failure, limit, money, type Config, type Profile, type Overview } from './api'
import { AdminChannels, AdminOrders, AdminProducts } from './AdminBilling'
import SettingsPanel from './SettingsPanel'
import Metrics from './Stats'
import { logout } from './User'

const actions: Record<string, string> = {
  admin_login: '管理员登录',
  password_change: '修改管理员密码',
  settings_verify: '设置身份验证',
  bind: '验证账户',
  issue: '开通地址',
  settings_save: '更新系统设置',
  settings_restore: '恢复文件配置',
  block: '停用',
  unblock: '恢复',
  grant: '手动授权',
  revoke: '取消手动授权',
  reset: '用户重置',
  link_create: '新增链接',
  link_reset: '重置链接',
  link_delete: '删除链接',
  admin_reset: '重置全部链接',
  limit: '设置限流',
  auth: '鉴权',
  billing_product: '保存加量商品',
  billing_product_delete: '删除加量商品',
  billing_channel: '保存支付通道',
  billing_channel_delete: '删除支付方式',
  billing_grant: '发放加量权益',
  billing_revoke: '撤销加量权益',
  billing_adjust: '调整加量权益',
  billing_order_manual_fulfill: '手动补单',
  billing_order_delete: '删除订单',
}
const prompts: Record<string, string> = {
  block: '停用后，该账户的所有密钥都将无法使用加速地址。原有 New API 服务不受影响。',
  unblock: '恢复后，符合开通条件的账户可以继续使用加速服务。',
  grant: '授权后，此账户无需满足累计消费条件即可使用加速服务。已停用的账户仍需手动恢复。',
  revoke: '取消授权后，系统将按账户累计消费判断开通资格。未达到开通条件的账户将无法使用加速地址。',
  admin_reset: '所有旧链接将立即失效，并生成一条随机链接。用户需重新登录并更新各客户端的 Base URL。',
}
type LogRow = {
  id: number
  uid: number
  actor_id: number
  detail: string
  action: string
  status: number
  created_at: string
  resource: string
  latency_ms: number
}
type Row = Partial<Profile & LogRow> & { uid: number }

function PasswordDialog({ close, expired }: { close: () => void; expired: (error: Error) => void }) {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  return (
    <Dialog open onClose={() => !busy && close()} maxWidth="xs" fullWidth>
      <form onSubmit={async (event) => {
        event.preventDefault()
        const data = new FormData(event.currentTarget)
        if (data.get('new_password') !== data.get('confirm')) {
          setError('两次输入的新密码不一致。')
          return
        }
        setBusy(true)
        setError('')
        try {
          await api('admin/password', {
            current_password: data.get('current_password'),
            new_password: data.get('new_password'),
          })
          location.replace('/admin')
        } catch (e) {
          if (e instanceof Failure && e.status === 401) expired(e)
          else setError((e as Error).message)
          setBusy(false)
        }
      }}>
        <DialogTitle>修改管理员密码</DialogTitle>
        <DialogContent>
          <p>保存后，所有设备都需要重新登录管理后台。</p>
          <TextField margin="normal" required label="当前密码" name="current_password" type="password" autoComplete="current-password" />
          <TextField margin="normal" required label="新密码" name="new_password" type="password" autoComplete="new-password" helperText="请使用至少 12 个字符。" slotProps={{ htmlInput: { minLength: 12 } }} />
          <TextField margin="normal" required label="确认新密码" name="confirm" type="password" autoComplete="new-password" />
          {error && <Alert severity="error">{error}</Alert>}
        </DialogContent>
        <DialogActions>
          <Button disabled={busy} onClick={close}>取消</Button>
          <Button disabled={busy} type="submit" variant="contained">保存并重新登录</Button>
        </DialogActions>
      </form>
    </Dialog>
  )
}

function Login({ done, message }: { done: () => void; message: string }) {
  const [error, setError] = useState(message)
  const [busy, setBusy] = useState(false)
  return (
    <Paper className="card admin-login" elevation={0}>
      <h2>管理员登录</h2>
      <p>请使用管理员账户登录。</p>
      <form
        onSubmit={async (e) => {
          e.preventDefault()
          setError('')
          setBusy(true)
          try {
            await api('admin/login', Object.fromEntries(new FormData(e.currentTarget)))
            done()
          } catch (e) {
            setError((e as Error).message)
          } finally {
            setBusy(false)
          }
        }}
      >
        <TextField autoComplete="username" label="用户名" name="username" required />
        <TextField autoComplete="current-password" type="password" label="密码" name="password" required />
        {error && <Alert severity="error">{error}</Alert>}
        <Button type="submit" disabled={busy} className="primary" variant="contained">
          登录
        </Button>
      </form>
    </Paper>
  )
}

export default function Admin({ cfg }: { cfg: Config }) {
  const [overview, setOverview] = useState<Overview | null>()
  const confirmingLogin = useRef(false)
  const [error, setError] = useState('')
  const [rows, setRows] = useState<{ items: Row[]; total: number }>({ items: [], total: 0 })
  const [page, setPage] = useState(0)
  const [tab, setTab] = useState(0)
  const [uid, setUid] = useState('')
  const [version, setVersion] = useState(0)
  const [busy, setBusy] = useState(false)
  const [selected, setSelected] = useState<Profile>()
  const [action, setAction] = useState('')
  const [rpm, setRPM] = useState('')
  const [saving, setSaving] = useState(false)
  const [changingPassword, setChangingPassword] = useState(false)
  const refresh = () => setVersion((v) => v + 1)
  const fail = (e: Error) => {
    if (e instanceof Failure && e.status === 401) {
      if (confirmingLogin.current) {
        setError('账号验证通过，但未能保持登录状态。请确认浏览器允许此网站使用 Cookie 后重试。')
      } else if (overview) {
        setError('登录已过期，请重新登录。')
      }
      setSelected(undefined)
      setChangingPassword(false)
      setRows({ items: [], total: 0 })
      setOverview(null)
    } else setError(e.message)
  }
  useEffect(() => {
    let live = true
    setError('')
    setBusy(true)
    const suffix = `?page=${page}&uid=${encodeURIComponent(uid)}&type=${tab === 2 ? 'audit' : 'auth'}`
    const timer = setTimeout(async () => {
      try {
        const info = await api<Overview>('admin/overview')
        if (!live) return
        setOverview(info)
        if (tab < 3) {
          const list = await api<typeof rows>('admin/' + (tab === 0 ? 'accounts' : 'events') + suffix)
          if (live) setRows(list)
        }
      } catch (e) {
        if (live) fail(e as Error)
      } finally {
        if (live) {
          confirmingLogin.current = false
          setBusy(false)
        }
      }
    }, 150)
    return () => {
      live = false
      clearTimeout(timer)
    }
  }, [version, tab, uid, page, cfg.revision])
  if (overview === null)
    return (
      <Login
        message={error}
        done={() => {
          confirmingLogin.current = true
          setOverview(undefined)
          refresh()
        }}
      />
    )
  if (!overview)
    return (
      <section className="page">
        {error ? (
          <Alert severity="error" action={<Button onClick={refresh}>重试</Button>}>
            {error}
          </Alert>
        ) : (
          <CircularProgress />
        )}
      </section>
    )
  const cols: GridColDef<Row>[] = [
    { field: 'uid', headerName: '账户 ID', width: 105 },
    ...(tab === 0
      ? [
          {
            field: 'used',
            headerName: '累计消费',
            width: 140,
            valueFormatter: (v: number | null) => (v == null ? '未授权查询' : money(v / cfg.unit)),
          },
          {
            field: 'eligible',
            headerName: '状态',
            width: 125,
            valueGetter: (_: unknown, a: Row) =>
              a.blocked ? '已停用' : a.granted ? '手动授权' : a.eligible ? '已开通' : '未达标',
          },
          {
            field: 'membership',
            headerName: '会员等级',
            width: 105,
            renderCell: ({ row }: { row: Row }) =>
              row.membership ? <span className="vip">VIP {row.membership.level}</span> : '—',
          },
          {
            field: 'rpm',
            headerName: '每分钟限额',
            width: 130,
            valueGetter: (_: unknown, row: Row) =>
              row.membership ? limit(row.membership.rpm) + (row.rpm != null ? ' · 自定义' : '') : '—',
          },
          {
            field: 'daily',
            headerName: '今日已用 / 上限',
            width: 165,
            valueGetter: (_: unknown, row: Row) =>
              row.membership
                ? `${row.membership.daily_used.toLocaleString()} / ${limit(row.membership.daily_limit)}`
                : '—',
          },
          { field: 'updated_at', headerName: '最近更新', minWidth: 190, flex: 1, valueFormatter: date },
          {
            field: 'op',
            headerName: '操作',
            width: 110,
            renderCell: ({ row }: { row: Row }) => (
              <Button
                onClick={() => {
                  setSelected(row as Profile)
                  setAction('')
                  setRPM(row.rpm?.toString() ?? '')
                }}
              >
                管理
              </Button>
            ),
          },
        ]
      : [
          { field: 'action', headerName: '操作', width: 155, valueFormatter: (v: string) => actions[v] || v },
          { field: 'resource', headerName: '接口', width: 160 },
          ...(tab === 2 ? [
            { field: 'actor_id', headerName: '管理员 ID', width: 120, valueFormatter: (id: number) => id || '—' },
            { field: 'detail', headerName: '变更内容', width: 300 },
          ] : []),
          { field: 'status', headerName: '状态码' },
          { field: 'latency_ms', headerName: '耗时 (ms)' },
          { field: 'created_at', headerName: '时间', minWidth: 185, flex: 1, valueFormatter: date },
        ]),
  ]
  const submit = async () => {
    if (!selected || !action) return
    setSaving(true)
    try {
      await api('admin/accounts/' + selected.uid, {
        action,
        rpm: action === 'limit' && rpm !== '' ? Number(rpm) : null,
      })
      setSelected(undefined)
      refresh()
    } catch (e) {
      setSelected(undefined)
      fail(e as Error)
    } finally {
      setSaving(false)
    }
  }
  return (
    <section className="page">
      <div className="row">
        <h2>管理后台</h2>
        <div>
          {tab < 3 && <Button onClick={refresh}>刷新</Button>}
          <Button onClick={() => setChangingPassword(true)}>修改密码</Button>
          <Button color="inherit" onClick={() => logout('admin').catch(fail)}>
            退出登录
          </Button>
        </div>
      </div>
      {error && <Alert severity="error">{error}</Alert>}
      <Metrics stats={overview.stats} />
      <Tabs
        value={tab}
        onChange={(_, v) => {
          setTab(v)
          setPage(0)
          setRows({ items: [], total: 0 })
        }}
        variant="scrollable"
      >
        {['账户管理', '鉴权记录', '操作记录', '系统设置', '加量商品', '支付通道', '加量订单'].map((name) => (
          <Tab label={name} key={name} />
        ))}
      </Tabs>
      {tab === 3 ? (
        <SettingsPanel revision={cfg.revision} onExpired={fail} />
      ) : tab === 4 ? (
        <AdminProducts fail={fail} />
      ) : tab === 5 ? (
        <AdminChannels fail={fail} />
      ) : tab === 6 ? (
        <AdminOrders fail={fail} />
      ) : (
        <>
          <div className="row">
            <span>
              共 {overview.total} 个账户，已停用 {overview.blocked} 个
            </span>
            <TextField
              size="small"
              sx={{ width: 235 }}
              label="搜索账户 ID"
              value={uid}
              onChange={(e) => {
                setUid(e.target.value.replace(/\D/g, ''))
                setPage(0)
              }}
            />
          </div>
          <div style={{ height: 560 }}>
            <DataGrid
              key={tab}
              rows={rows.items}
              columns={cols}
              getRowId={(r) => r.id ?? r.uid}
              rowCount={rows.total}
              loading={busy}
              localeText={zhCN.components.MuiDataGrid.defaultProps.localeText}
              paginationMode="server"
              paginationModel={{ page, pageSize: 20 }}
              onPaginationModelChange={(m) => setPage(m.page)}
              pageSizeOptions={[20]}
              disableRowSelectionOnClick
              disableColumnSorting
              disableColumnFilter
            />
          </div>
        </>
      )}
      {changingPassword && <PasswordDialog close={() => setChangingPassword(false)} expired={fail} />}
      <Dialog open={!!selected} onClose={() => setSelected(undefined)}>
        {selected && (
          <>
            <DialogTitle>
              {action ? actions[action] : '管理账户'} · {selected.uid}
            </DialogTitle>
            <DialogContent>
              <div className="manage">
                {!action &&
                  selected.links.map((link) => (
                    <code key={link.route}>
                      {link.active ? '' : '已暂停 · '}
                      {link.base_url}
                    </code>
                  ))}
                {action ? (
                  <>
                    {prompts[action] && <p>{prompts[action]}</p>}
                    {action === 'limit' && (
                      <TextField
                        value={rpm}
                        label="每分钟最大请求数"
                        helperText="留空跟随会员等级，0 表示每分钟不限。每日上限仍按等级执行。"
                        onChange={(e) => setRPM(e.target.value.replace(/\D/g, ''))}
                      />
                    )}
                  </>
                ) : (
                  [
                    selected.blocked ? 'unblock' : 'block',
                    selected.granted ? 'revoke' : 'grant',
                    'limit',
                    ...(selected.links.length ? ['admin_reset'] : []),
                  ].map((a) => (
                    <Button variant="outlined" key={a} onClick={() => setAction(a)}>
                      {actions[a]}
                    </Button>
                  ))
                )}
              </div>
            </DialogContent>
            <DialogActions>
              <Button onClick={() => setSelected(undefined)}>{action ? '取消' : '关闭'}</Button>
              {action && (
                <Button
                  variant="contained"
                  color={['block', 'revoke', 'admin_reset'].includes(action) ? 'error' : 'primary'}
                  disabled={saving}
                  onClick={submit}
                >
                  {action === 'limit' ? '保存设置' : '确认' + actions[action]}
                </Button>
              )}
            </DialogActions>
          </>
        )}
      </Dialog>
    </section>
  )
}
