import { useEffect, useMemo, useState } from 'react'
import {
  Alert,
  Button,
  Chip,
  CircularProgress,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  FormControl,
  InputLabel,
  MenuItem,
  Paper,
  Select,
} from '@mui/material'
import Bolt from '@mui/icons-material/BoltOutlined'
import { api, bytes, date, Failure, yuan, type BillingCatalog, type Me, type Offer, type PayOrder } from './api'

const statusText: Record<string, string> = {
  pending: '待支付',
  paid: '已支付',
  fulfilled: '已到账',
  expired: '已过期',
  failed: '失败',
}

function discountLabel(vipLevel: number, discountRate: number) {
  return vipLevel === 0 ? `优惠减 ${discountRate}%` : `VIP ${vipLevel} 减 ${discountRate}%`
}

export default function Billing({ fail }: { fail: (e: Error) => void }) {
  const [catalog, setCatalog] = useState<BillingCatalog>()
  const [orders, setOrders] = useState<PayOrder[]>([])
  const [channel, setChannel] = useState(0)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const [pending, setPending] = useState<Offer>()
  const orderNo = useMemo(() => new URLSearchParams(location.search).get('order') || '', [])

  const load = async () => {
    const [next, history] = await Promise.all([
      api<BillingCatalog>('user/billing'),
      api<{ items: PayOrder[] }>('user/orders'),
    ])
    setCatalog(next)
    setOrders(history.items)
    if (!channel && next.channels?.[0]) setChannel(next.channels[0].id)
  }

  useEffect(() => {
    load().catch((e) => fail(e as Error))
  }, [])

  useEffect(() => {
    if (!orderNo) return
    let live = true
    let tries = 0
    const poll = async () => {
      try {
        const order = await api<PayOrder>('user/orders/' + encodeURIComponent(orderNo))
        if (!live) return
        if (order.status === 'fulfilled') {
          setNotice('支付成功，加量权益已到账。')
          await load()
          return
        }
        if (order.status === 'expired' || order.status === 'failed') {
          setError('订单尚未完成支付。如已付款，请稍候或联系管理员对账。')
          return
        }
        if (tries++ < 30) window.setTimeout(poll, 2000)
      } catch (e) {
        if (live) fail(e as Error)
      }
    }
    poll()
    return () => {
      live = false
    }
  }, [orderNo])

  if (!catalog) return error ? <Alert severity="error">{error}</Alert> : <CircularProgress />
  const boost = catalog.boost ?? { enabled: false, traffic_remaining: null, traffic_used: 0, free_traffic_bytes: 0, free_remaining: null, request_remaining: 0, boost_rpm: 0, boost_links: 0, boost_custom: 0, expires_at: null, items: [] }
  if (!catalog.enabled && boost.items.length === 0) return null

  const buy = async (product: Offer) => {
    if (!channel && product.payable_amount > 0) {
      setError('请选择支付通道。')
      return
    }
    setBusy(true)
    setError('')
    try {
      const created = await api<{ pay_url: string; fulfilled?: boolean }>('user/orders', {
        product_id: product.id,
        channel_id: channel || catalog.channels?.[0]?.id,
      })
      if (created.fulfilled || !created.pay_url) {
        setNotice('升级已完成，加量权益已到账。')
        setPending(undefined)
        await load()
        setBusy(false)
        return
      }
      location.assign(created.pay_url)
    } catch (e) {
      if (e instanceof Failure && e.status === 401) fail(e)
      else setError((e as Error).message)
      setBusy(false)
    }
  }

  return (
    <>
      <Paper className="card billing" elevation={0}>
        <div className="row">
          <h3>
            <Bolt fontSize="small" />
            加量权益
          </h3>
          {boost.expires_at && <span>最近到期 {date(boost.expires_at)}</span>}
        </div>
        <dl className="allowance">
          <div>
            <dt>付费流量剩余</dt>
            <dd>{boost.traffic_remaining == null ? '未购买' : bytes(boost.traffic_remaining)}</dd>
          </div>
          <div>
            <dt>加量请求剩余</dt>
            <dd>{boost.request_remaining.toLocaleString('zh-CN')}</dd>
          </div>
          <div>
            <dt>生效加速</dt>
            <dd>
              {boost.boost_rpm || boost.boost_links
                ? `RPM +${boost.boost_rpm} · 链接 +${boost.boost_links}`
                : '无'}
            </dd>
          </div>
        </dl>
        {boost.free_remaining != null && <p>今日免费流量剩余 {bytes(boost.free_remaining)}。</p>}
        <p>会员次数用尽后，才会消耗加量包和订阅中的额外请求。未用完的付费额度不会结转到下一周期，到期即失效。加量商品一经售出，不支持退款。</p>
      </Paper>
      {catalog.enabled && (
        <Paper className="card" elevation={0}>
          <div className="row">
            <h3>购买加量</h3>
            {(catalog.channels ?? []).length > 0 && (
              <FormControl size="small" sx={{ minWidth: 180 }}>
                <InputLabel id="pay-channel">支付通道</InputLabel>
                <Select
                  labelId="pay-channel"
                  label="支付通道"
                  value={channel || ''}
                  onChange={(e) => setChannel(Number(e.target.value))}
                >
                  {(catalog.channels ?? []).map((item) => (
                    <MenuItem key={item.id} value={item.id}>
                      {item.label || item.name} · {item.method}
                    </MenuItem>
                  ))}
                </Select>
              </FormControl>
            )}
          </div>
          {notice && <Alert severity="success">{notice}</Alert>}
          {error && <Alert severity="error">{error}</Alert>}
          <div className="plan-grid">
            {(catalog.products ?? []).map((product) => (
              <Paper key={product.id} className={'plan-card' + (product.highlight ? ' highlight' : '')} elevation={0}>
                <div className="row">
                  <strong>{product.name}</strong>
                  {product.badge && <Chip size="small" label={product.badge} />}
                </div>
                <p>{product.description || (product.kind === 'subscription' ? '周期订阅' : '加量包')}</p>
                <div className="price-row">
                  {product.discount_rate > 0 || product.upgrade_credit > 0 ? (
                    <>
                      <s>{yuan(product.original_amount, product.currency)}</s>
                      <b>{yuan(product.payable_amount, product.currency)}</b>
                      {product.discount_rate > 0 && (
                        <Chip size="small" color="primary" label={discountLabel(product.vip_level, product.discount_rate)} />
                      )}
                      {product.upgrade_credit > 0 && <Chip size="small" label="升级抵扣" />}
                    </>
                  ) : (
                    <b>{yuan(product.payable_amount, product.currency)}</b>
                  )}
                </div>
                <ul>
                  {product.kind === 'subscription' && <li>有效期 {product.validity_days} 天 · 档位 {product.rank}</li>}
                  {product.kind === 'pack' && <li>{product.validity_days ? `有效期 ${product.validity_days} 天` : '不过期'}</li>}
                  {product.traffic_bytes > 0 && <li>流量 {bytes(product.traffic_bytes)}</li>}
                  {product.extra_daily > 0 && <li>每日额外请求 {product.extra_daily}</li>}
                  {product.extra_total > 0 && <li>额外请求 {product.extra_total}</li>}
                  {product.boost_rpm > 0 && <li>RPM +{product.boost_rpm}</li>}
                  {product.boost_links > 0 && <li>链接 +{product.boost_links}</li>}
                </ul>
                <Button variant="contained" disabled={busy || (!(catalog.channels ?? []).length && product.payable_amount > 0)} onClick={() => setPending(product)}>
                  {product.from_entitlement_id ? '升级' : '立即购买'}
                </Button>
              </Paper>
            ))}
          </div>
        </Paper>
      )}
      {orders.length > 0 && (
        <Paper className="card" elevation={0}>
          <h3>订单记录</h3>
          <table className="tier-table" aria-label="加量订单">
            <thead>
              <tr>
                <th>商品</th>
                <th>应付</th>
                <th>状态</th>
                <th>时间</th>
              </tr>
            </thead>
            <tbody>
              {orders.map((order) => (
                <tr key={order.id}>
                  <th scope="row">{order.product_name}</th>
                  <td>
                    {(order.discount_rate > 0 || order.upgrade_credit > 0) && <s>{yuan(order.original_amount, order.currency)} </s>}
                    {yuan(order.payable_amount, order.currency)}
                  </td>
                  <td>{statusText[order.status] || order.status}</td>
                  <td>{date(order.created_at)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </Paper>
      )}
      <Dialog open={!!pending} onClose={() => !busy && setPending(undefined)} maxWidth="xs" fullWidth>
        {pending && (
          <>
            <DialogTitle>{pending.from_entitlement_id ? '确认升级' : '确认购买'}</DialogTitle>
            <DialogContent>
              <p>{pending.name}</p>
              <dl className="checkout-summary">
                <div>
                  <dt>原价</dt>
                  <dd>{yuan(pending.original_amount, pending.currency)}</dd>
                </div>
                <div>
                  <dt>会员折扣</dt>
                  <dd>{pending.discount_rate ? discountLabel(pending.vip_level, pending.discount_rate) : '无'}</dd>
                </div>
                {pending.from_entitlement_id > 0 && (
                  <>
                    <div>
                      <dt>旧套餐抵扣</dt>
                      <dd>-{yuan(pending.upgrade_credit, pending.currency)}</dd>
                    </div>
                    <div>
                      <dt>已用额度扣减</dt>
                      <dd>
                        流量 {bytes(pending.used_traffic)}，请求 {pending.used_requests}；升级后剩余流量{' '}
                        {bytes(pending.new_traffic_remain)}，请求 {pending.new_request_remain}
                      </dd>
                    </div>
                  </>
                )}
                <div>
                  <dt>应付</dt>
                  <dd>{yuan(pending.payable_amount, pending.currency)}</dd>
                </div>
              </dl>
              <Alert severity="warning">加量订阅与加量包一经支付即生效，不支持退款。</Alert>
            </DialogContent>
            <DialogActions>
              <Button disabled={busy} onClick={() => setPending(undefined)}>
                取消
              </Button>
              <Button variant="contained" disabled={busy} onClick={() => buy(pending)}>
                确认并支付
              </Button>
            </DialogActions>
          </>
        )}
      </Dialog>
    </>
  )
}

export function BoostSummary({ profile }: { profile: Me['profile'] }) {
  if (!profile.boost || (!profile.boost.enabled && (profile.boost.items ?? []).length === 0)) return null
  return (
    <p className="boost-line">
      加量流量 {profile.boost.traffic_remaining == null ? '—' : bytes(profile.boost.traffic_remaining)}
      {profile.boost.expires_at ? ` · 到期 ${date(profile.boost.expires_at)}` : ''}
      {profile.boost.boost_rpm ? ` · RPM +${profile.boost.boost_rpm}` : ''}
    </p>
  )
}
