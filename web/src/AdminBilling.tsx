import { useEffect, useState } from 'react'
import {
  Alert,
  Button,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  FormControlLabel,
  Paper,
  Switch,
  TextField,
} from '@mui/material'
import { DataGrid, type GridColDef } from '@mui/x-data-grid'
import { zhCN } from '@mui/x-data-grid/locales'
import {
  api,
  bytes,
  date,
  yuan,
  type BillingSettings,
  type Boost,
  type Channel,
  type PayOrder,
  type Product,
} from './api'

function ConfirmDialog({
  title,
  body,
  confirm,
  busy,
  error,
  onClose,
  onConfirm,
}: {
  title: string
  body: string
  confirm: string
  busy: boolean
  error?: string
  onClose: () => void
  onConfirm: () => void
}) {
  return (
    <Dialog open onClose={() => !busy && onClose()} maxWidth="xs" fullWidth>
      <DialogTitle>{title}</DialogTitle>
      <DialogContent>
        <p>{body}</p>
        {error && <Alert severity="error">{error}</Alert>}
      </DialogContent>
      <DialogActions>
        <Button disabled={busy} onClick={onClose}>
          取消
        </Button>
        <Button color="error" variant="contained" disabled={busy} onClick={onConfirm}>
          {confirm}
        </Button>
      </DialogActions>
    </Dialog>
  )
}

const emptyProduct: Product = {
  id: 0,
  kind: 'subscription',
  name: '',
  description: '',
  badge: '',
  highlight: false,
  enabled: true,
  sort: 0,
  price_cents: 100,
  currency: 'CNY',
  validity_days: 30,
  traffic_bytes: 1 << 30,
  extra_daily: 0,
  extra_total: 0,
  boost_rpm: 0,
  boost_links: 0,
  boost_custom: 0,
  rank: 1,
  vip_discount: true,
}

const emptyChannel: Channel = {
  id: 0,
  name: '',
  api_base: 'https://pay.example.com',
  pid: '',
  secret: '',
  method: 'alipay',
  icon: '',
  label: '',
  enabled: true,
  sort: 0,
  timeout_minutes: 0,
  checkout_mode: 'auto',
}

export function AdminProducts({ fail }: { fail: (e: Error) => void }) {
  const [items, setItems] = useState<Product[]>([])
  const [draft, setDraft] = useState<Product>(emptyProduct)
  const [settings, setSettings] = useState<BillingSettings>()
  const [error, setError] = useState('')
  const [removing, setRemoving] = useState<Product>()
  const [busy, setBusy] = useState(false)
  const [modalError, setModalError] = useState('')
  const load = () =>
    Promise.all([api<{ items: Product[] }>('admin/billing/products'), api<BillingSettings>('admin/billing/settings')])
      .then(([list, cfg]) => {
        setItems(list.items)
        setSettings(cfg)
      })
      .catch((e) => fail(e as Error))
  useEffect(() => {
    load()
  }, [])
  const save = async () => {
    setError('')
    try {
      const list = await api<{ items: Product[] }>('admin/billing/products', draft)
      setItems(list.items)
      setDraft(emptyProduct)
    } catch (e) {
      setError((e as Error).message)
    }
  }
  return (
    <>
      <Paper className="card" elevation={0}>
        <h3>加量商品</h3>
        <p>订阅按有效天数发放，加量包可设过期或不过期。关闭 VIP 折扣后按原价结算。</p>
        {error && <Alert severity="error">{error}</Alert>}
        <div className="settings-grid">
          <TextField label="名称" value={draft.name} onChange={(e) => setDraft({ ...draft, name: e.target.value })} />
          <TextField
            select
            label="类型"
            value={draft.kind}
            onChange={(e) => setDraft({ ...draft, kind: e.target.value as Product['kind'] })}
            slotProps={{ select: { native: true } }}
          >
            <option value="subscription">周期订阅</option>
            <option value="pack">加量包</option>
          </TextField>
          <TextField
            type="number"
            label="价格（分）"
            value={draft.price_cents}
            onChange={(e) => setDraft({ ...draft, price_cents: Number(e.target.value) })}
          />
          <TextField label="货币" value={draft.currency} onChange={(e) => setDraft({ ...draft, currency: e.target.value })} />
          <TextField
            type="number"
            label="有效天数"
            value={draft.validity_days}
            onChange={(e) => setDraft({ ...draft, validity_days: Number(e.target.value) })}
          />
          <TextField
            type="number"
            label="流量（字节）"
            value={draft.traffic_bytes}
            onChange={(e) => setDraft({ ...draft, traffic_bytes: Number(e.target.value) })}
          />
          <TextField
            type="number"
            label="额外每日请求"
            value={draft.extra_daily}
            onChange={(e) => setDraft({ ...draft, extra_daily: Number(e.target.value) })}
          />
          <TextField
            type="number"
            label="额外总请求"
            value={draft.extra_total}
            onChange={(e) => setDraft({ ...draft, extra_total: Number(e.target.value) })}
          />
          <TextField type="number" label="提升 RPM" value={draft.boost_rpm} onChange={(e) => setDraft({ ...draft, boost_rpm: Number(e.target.value) })} />
          <TextField type="number" label="提升链接数" value={draft.boost_links} onChange={(e) => setDraft({ ...draft, boost_links: Number(e.target.value) })} />
          <TextField
            type="number"
            label="提升自定义名额"
            value={draft.boost_custom}
            onChange={(e) => setDraft({ ...draft, boost_custom: Number(e.target.value) })}
          />
          <TextField type="number" label="档位（升级用，越大越高）" value={draft.rank} onChange={(e) => setDraft({ ...draft, rank: Number(e.target.value) })} />
          <TextField type="number" label="排序" value={draft.sort} onChange={(e) => setDraft({ ...draft, sort: Number(e.target.value) })} />
          <TextField label="角标" value={draft.badge} onChange={(e) => setDraft({ ...draft, badge: e.target.value })} />
          <TextField label="描述" value={draft.description} onChange={(e) => setDraft({ ...draft, description: e.target.value })} />
        </div>
        <FormControlLabel control={<Switch checked={draft.enabled} onChange={(_, enabled) => setDraft({ ...draft, enabled })} />} label="上架" />
        <FormControlLabel control={<Switch checked={draft.highlight} onChange={(_, highlight) => setDraft({ ...draft, highlight })} />} label="高亮" />
        <FormControlLabel
          control={<Switch checked={draft.vip_discount} onChange={(_, vip_discount) => setDraft({ ...draft, vip_discount })} />}
          label="适用会员折扣"
        />
        <div className="settings-actions">
          <Button variant="contained" onClick={save}>
            保存商品
          </Button>
          <Button onClick={() => setDraft(emptyProduct)}>清空</Button>
        </div>
        <table className="tier-table">
          <thead>
            <tr>
              <th>商品</th>
              <th>价格</th>
              <th>状态</th>
              <th></th>
            </tr>
          </thead>
          <tbody>
            {items.map((item) => (
              <tr key={item.id}>
                <th scope="row">
                  {item.name} · {item.kind === 'subscription' ? '订阅' : '加量包'}
                </th>
                <td>{yuan(item.price_cents, item.currency)}</td>
                <td>{item.enabled ? '上架' : '下架'}</td>
                <td>
                  <Button onClick={() => setDraft(item)}>编辑</Button>
                  <Button
                    color="error"
                    onClick={() => {
                      setModalError('')
                      setRemoving(item)
                    }}
                  >
                    删除
                  </Button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </Paper>
      {removing && (
        <ConfirmDialog
          title="删除商品"
          body={`确定删除「${removing.name}」？已售出订单快照和已发放权益不会受影响。`}
          confirm="删除商品"
          busy={busy}
          error={modalError}
          onClose={() => setRemoving(undefined)}
          onConfirm={() => {
            setBusy(true)
            setModalError('')
            api<{ items: Product[] }>('admin/billing/products/' + removing.id, {}, 'DELETE')
              .then((list) => {
                setItems(list.items)
                if (draft.id === removing.id) setDraft(emptyProduct)
                setRemoving(undefined)
              })
              .catch((e) => setModalError((e as Error).message))
              .finally(() => setBusy(false))
          }}
        />
      )}
      {settings && (
        <Paper className="card" elevation={0}>
          <h3>计量设置</h3>
          <div className="settings-grid">
            <TextField
              type="number"
              label="订单超时（分钟）"
              value={settings.order_ttl_minutes}
              onChange={(e) => setSettings({ ...settings, order_ttl_minutes: Number(e.target.value) })}
            />
            <TextField
              type="number"
              label="单请求最大字节，0 不额外限制"
              value={settings.max_request_bytes}
              onChange={(e) => setSettings({ ...settings, max_request_bytes: Number(e.target.value) })}
            />
            <TextField
              type="number"
              label="每日免费流量字节，0 表示不限"
              value={settings.free_traffic_bytes}
              onChange={(e) => setSettings({ ...settings, free_traffic_bytes: Number(e.target.value) })}
            />
          </div>
          <Button
            variant="contained"
            onClick={() => api<BillingSettings>('admin/billing/settings', settings).then(setSettings).catch((e) => setError(e.message))}
          >
            保存计量设置
          </Button>
        </Paper>
      )}
    </>
  )
}

export function AdminChannels({ fail }: { fail: (e: Error) => void }) {
  const [items, setItems] = useState<Channel[]>([])
  const [draft, setDraft] = useState<Channel>(emptyChannel)
  const [error, setError] = useState('')
  const [removing, setRemoving] = useState<Channel>()
  const [busy, setBusy] = useState(false)
  const [modalError, setModalError] = useState('')
  const load = () =>
    api<{ items: Channel[] }>('admin/billing/channels')
      .then((list) => setItems(list.items))
      .catch((e) => fail(e as Error))
  useEffect(() => {
    load()
  }, [])
  return (
    <Paper className="card" elevation={0}>
      <h3>支付通道</h3>
        <p>支持国内易支付及 GMPay Edge 等 EPay 兼容接口。密钥只保存，不回显。USDT 通道请选择 usdt。通道超时留 0 则跟随全局分钟数，便于等待链上确认。</p>
      {error && <Alert severity="error">{error}</Alert>}
      <div className="settings-grid">
        <TextField label="名称" value={draft.name} onChange={(e) => setDraft({ ...draft, name: e.target.value })} />
        <TextField label="接口地址" value={draft.api_base} onChange={(e) => setDraft({ ...draft, api_base: e.target.value })} />
        <TextField label="PID" value={draft.pid} onChange={(e) => setDraft({ ...draft, pid: e.target.value })} />
        <TextField
          label={draft.id ? '密钥（留空保持不变）' : '密钥'}
          type="password"
          value={draft.secret || ''}
          onChange={(e) => setDraft({ ...draft, secret: e.target.value })}
        />
        <TextField
          select
          label="方式"
          value={draft.method}
          onChange={(e) => setDraft({ ...draft, method: e.target.value as Channel['method'] })}
          slotProps={{ select: { native: true } }}
        >
          <option value="alipay">alipay</option>
          <option value="wxpay">wxpay</option>
          <option value="usdt">usdt</option>
        </TextField>
        <TextField label="显示标签" value={draft.label} onChange={(e) => setDraft({ ...draft, label: e.target.value })} />
        <TextField label="图标 URL" value={draft.icon} onChange={(e) => setDraft({ ...draft, icon: e.target.value })} />
        <TextField type="number" label="排序" value={draft.sort} onChange={(e) => setDraft({ ...draft, sort: Number(e.target.value) })} />
        <TextField
          type="number"
          label="超时分钟（0 跟随全局）"
          value={draft.timeout_minutes}
          onChange={(e) => setDraft({ ...draft, timeout_minutes: Number(e.target.value) })}
        />
        <TextField
          select
          label="结账方式"
          value={draft.checkout_mode || 'auto'}
          onChange={(e) => setDraft({ ...draft, checkout_mode: e.target.value as Channel['checkout_mode'] })}
          slotProps={{ select: { native: true } }}
        >
          <option value="auto">自动识别</option>
          <option value="mapi">mapi.php</option>
          <option value="submit">submit.php</option>
        </TextField>
      </div>
      <FormControlLabel control={<Switch checked={draft.enabled} onChange={(_, enabled) => setDraft({ ...draft, enabled })} />} label="启用" />
      <div className="settings-actions">
        <Button
          variant="contained"
          onClick={() =>
            api<{ items: Channel[] }>('admin/billing/channels', draft)
              .then((list) => {
                setItems(list.items)
                setDraft(emptyChannel)
              })
              .catch((e) => setError(e.message))
          }
        >
          保存通道
        </Button>
      </div>
      <table className="tier-table">
        <thead>
          <tr>
            <th>通道</th>
            <th>方式</th>
            <th>状态</th>
            <th></th>
          </tr>
        </thead>
        <tbody>
          {items.map((item) => (
            <tr key={item.id}>
              <th scope="row">{item.name}</th>
              <td>{item.method}</td>
              <td>{item.enabled ? '启用' : '停用'}</td>
              <td>
                <Button onClick={() => setDraft({ ...item, secret: '' })}>编辑</Button>
                <Button
                  color="error"
                  onClick={() => {
                    setModalError('')
                    setRemoving(item)
                  }}
                >
                  删除
                </Button>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
      {removing && (
        <ConfirmDialog
          title="删除支付方式"
          body={`确定删除「${removing.name}」？历史订单仍会保留，但无法再通过该通道发起新的支付。`}
          confirm="删除支付方式"
          busy={busy}
          error={modalError}
          onClose={() => setRemoving(undefined)}
          onConfirm={() => {
            setBusy(true)
            setModalError('')
            api<{ items: Channel[] }>('admin/billing/channels/' + removing.id, {}, 'DELETE')
              .then((list) => {
                setItems(list.items)
                if (draft.id === removing.id) setDraft(emptyChannel)
                setRemoving(undefined)
              })
              .catch((e) => setModalError((e as Error).message))
              .finally(() => setBusy(false))
          }}
        />
      )}
    </Paper>
  )
}

export function AdminOrders({ fail }: { fail: (e: Error) => void }) {
  const [rows, setRows] = useState<{ items: PayOrder[]; total: number }>({ items: [], total: 0 })
  const [page, setPage] = useState(0)
  const [uid, setUid] = useState('')
  const [entUid, setEntUid] = useState('')
  const [boost, setBoost] = useState<Boost>()
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [pending, setPending] = useState<{ kind: 'reconcile' | 'fulfill' | 'delete'; order: PayOrder }>()
  const [modalError, setModalError] = useState('')
  const load = () =>
    api<typeof rows>(`admin/billing/orders?page=${page}&uid=${encodeURIComponent(uid)}`)
      .then(setRows)
      .catch((e) => fail(e as Error))
  useEffect(() => {
    load()
  }, [page, uid])
  const runPending = () => {
    if (!pending) return
    setBusy(true)
    setModalError('')
    const done = () => {
      setPending(undefined)
      return load()
    }
    const req =
      pending.kind === 'reconcile'
        ? api('admin/billing/reconcile', { out_trade_no: pending.order.out_trade_no })
        : pending.kind === 'fulfill'
          ? api('admin/billing/orders/' + encodeURIComponent(pending.order.out_trade_no) + '/fulfill', {})
          : api('admin/billing/orders/' + encodeURIComponent(pending.order.out_trade_no), {}, 'DELETE')
    req.then(done).catch((e) => setModalError((e as Error).message)).finally(() => setBusy(false))
  }
  const cols: GridColDef<PayOrder>[] = [
    { field: 'out_trade_no', headerName: '订单号', width: 220 },
    { field: 'uid', headerName: '账户', width: 90 },
    { field: 'product_name', headerName: '商品', width: 140 },
    {
      field: 'payable_amount',
      headerName: '应付',
      width: 160,
      valueGetter: (_: unknown, row: PayOrder) =>
        (row.discount_rate ? `${yuan(row.original_amount, row.currency)} → ` : '') + yuan(row.payable_amount, row.currency),
    },
    { field: 'vip_level', headerName: 'VIP', width: 70 },
    { field: 'discount_rate', headerName: '折扣%', width: 80 },
    { field: 'status', headerName: '状态', width: 100 },
    {
      field: 'upgrade_fallback',
      headerName: '升级回退',
      width: 100,
      valueGetter: (_: unknown, row: PayOrder) => (row.upgrade_fallback ? '是' : ''),
    },
    { field: 'created_at', headerName: '时间', minWidth: 180, flex: 1, valueFormatter: date },
    {
      field: 'op',
      headerName: '操作',
      width: 280,
      sortable: false,
      renderCell: ({ row }) => (
        <>
          {row.status !== 'fulfilled' && (
            <Button
              onClick={() => {
                setModalError('')
                setPending({ kind: 'reconcile', order: row })
              }}
            >
              查单补发
            </Button>
          )}
          {row.status !== 'fulfilled' && (
            <Button
              onClick={() => {
                setModalError('')
                setPending({ kind: 'fulfill', order: row })
              }}
            >
              手动补单
            </Button>
          )}
          <Button
            color="error"
            onClick={() => {
              setModalError('')
              setPending({ kind: 'delete', order: row })
            }}
          >
            删除
          </Button>
        </>
      ),
    },
  ]
  return (
    <>
      {error && <Alert severity="error">{error}</Alert>}
      <div className="row">
        <TextField size="small" label="账户 ID" value={uid} onChange={(e) => setUid(e.target.value.replace(/\D/g, ''))} />
      </div>
      {pending && (
        <ConfirmDialog
          title={pending.kind === 'delete' ? '删除订单' : pending.kind === 'fulfill' ? '手动补单' : '查单补发'}
          body={
            pending.kind === 'delete'
              ? pending.order.status === 'fulfilled'
                ? `确定删除订单 ${pending.order.out_trade_no}？删除订单记录不会撤销已经发放的加量权益。`
                : pending.order.status === 'pending'
                  ? `订单 ${pending.order.out_trade_no} 仍待支付，删除前请等待超时或确认状态。`
                  : `确定删除订单 ${pending.order.out_trade_no}？此操作不可恢复。`
              : pending.kind === 'fulfill'
                ? `确定将订单 ${pending.order.out_trade_no} 手动标记为已支付并发放权益？已到账订单不会重复发放。`
                : `将向支付通道查询订单 ${pending.order.out_trade_no}，若上游确认已支付则补发权益。`
          }
          confirm={pending.kind === 'delete' ? '删除订单' : pending.kind === 'fulfill' ? '确认补单' : '查询并补发'}
          busy={busy}
          error={modalError}
          onClose={() => setPending(undefined)}
          onConfirm={runPending}
        />
      )}
      <div style={{ height: 480 }}>
        <DataGrid
          rows={rows.items}
          columns={cols}
          rowCount={rows.total}
          localeText={zhCN.components.MuiDataGrid.defaultProps.localeText}
          paginationMode="server"
          paginationModel={{ page, pageSize: 20 }}
          onPaginationModelChange={(m) => setPage(m.page)}
          pageSizeOptions={[20]}
          disableRowSelectionOnClick
        />
      </div>
      <Paper className="card" elevation={0}>
        <h3>用户加量权益</h3>
        <div className="row">
          <TextField size="small" label="查看账户 ID" value={entUid} onChange={(e) => setEntUid(e.target.value.replace(/\D/g, ''))} />
          <Button
            onClick={() =>
              api<Boost>('admin/billing/entitlements?uid=' + entUid)
                .then(setBoost)
                .catch((e) => setError(e.message))
            }
          >
            查询
          </Button>
        </div>
        {boost && (
          <>
            <p>
              流量剩余 {boost.traffic_remaining == null ? '—' : bytes(boost.traffic_remaining)}，请求剩余 {boost.request_remaining}
            </p>
            {boost.items.map((item) => (
              <div className="row" key={item.id}>
                <span>
                  {item.name} · {item.kind} · 流量 {bytes(item.traffic_total - item.traffic_used)}
                </span>
                <Button
                  color="error"
                  onClick={() =>
                    api<Boost>('admin/billing/entitlements', { uid: item.uid, entitlement_id: item.id, action: 'revoke' })
                      .then(setBoost)
                      .catch((e) => setError(e.message))
                  }
                >
                  撤销
                </Button>
              </div>
            ))}
            <Button
              onClick={() =>
                api<Boost>('admin/billing/entitlements', {
                  uid: Number(entUid),
                  action: 'grant',
                  traffic_bytes: 1 << 30,
                  extra_total: 1000,
                })
                  .then(setBoost)
                  .catch((e) => setError(e.message))
              }
            >
              手动发放 1GB + 1000 次
            </Button>
          </>
        )}
      </Paper>
    </>
  )
}
