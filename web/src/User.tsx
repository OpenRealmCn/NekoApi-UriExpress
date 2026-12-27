import { useEffect, useState } from 'react'
import {
  Alert,
  Button,
  Checkbox,
  CircularProgress,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  FormControlLabel,
  IconButton,
  InputAdornment,
  LinearProgress,
  Paper,
  TextField,
} from '@mui/material'
import Eye from '@mui/icons-material/VisibilityOutlined'
import Hide from '@mui/icons-material/VisibilityOffOutlined'
import Key from '@mui/icons-material/KeyRounded'
import Lock from '@mui/icons-material/LockOutlined'
import Arrow from '@mui/icons-material/ArrowForwardRounded'
import { api, date, Failure, money, type Activation, type Config, type Me } from './api'
import Links from './Links'
import Billing, { BoostSummary } from './Billing'
import { MemberCard, TierTable } from './Membership'
import Metrics from './Stats'
import Train from './Train'

export function Docs({ cfg }: { cfg: Config }) {
  const paths = cfg.forwarding.filter((r) => r.enabled)
  const version = paths.find((r) => r.path === '/v1' || r.path === '/v2')?.path
  const hasAPI = paths.some((r) => r.path === '/api')
  const publicStatus = cfg.public_paths.includes('/api/status')
  return (
    <article className="page narrow">
      <h2>接入指南</h2>
      <p>专属地址用于配置客户端。直接在浏览器中打开会显示本指南，连接是否成功请在客户端验证。</p>
      <h3>1. 获取专属地址</h3>
      <p>
        在首页输入 New API 的 API 密钥并验证账户。
        {cfg.minimum > 0 &&
          `首次开通需要密钥具备账户额度查询权限，且账户累计消费达到 ${money(cfg.minimum)}。`}
        验证通过后，在控制台复制加速地址。新密钥如果没有调用记录，可自行调用一次，或在阅读条款后确认自动激活。
      </p>
      <h3>2. 配置客户端</h3>
      <p>
        将复制的地址填入客户端的 Base URL，沿用原有的 API Key
        和模型名称。同一条链接可访问所有已开放的接口，客户端请求中的版本会自动保留。 当前开放：
        <code>{paths.map((r) => r.path).join('、')}</code>。
      </p>
      <pre>{`${cfg.public_url}/myapp/`}</pre>
      <p>
        示例中的 <code>myapp</code> 是专属前缀，请以控制台显示的地址为准。
        {version && (
          <>
            如果客户端只追加 <code>models</code> 或 <code>chat/completions</code> 等常用接口名，
            网关会自动补上 <code>{version}</code>。
          </>
        )}
      </p>
      <h3>3. 验证连接</h3>
      <p>
        将环境变量 <code>BASE_URL</code> 设为控制台复制的专属地址，<code>NEW_API_KEY</code> 设为同一账户的有效密钥。
        收到 <code>401</code> 时，请检查客户端是否发送了 <code>Authorization</code> 请求头，以及密钥是否有效。
      </p>
      {version && (
        <>
          <p>在客户端刷新模型列表，或执行以下命令。返回模型列表即表示接入成功。</p>
          <pre>{`curl "\${BASE_URL%/}${version}/models" -H "Authorization: Bearer $NEW_API_KEY"`}</pre>
        </>
      )}
      {hasAPI && (
        <>
          <h3>查询站点状态</h3>
          <p>
            查询 New API 站点状态时，在专属地址后追加 <code>api/status</code>，例如 <code>/myapp/api/status</code>。
            {publicStatus ? '此站点允许免密钥查询状态。' : '此站点要求使用同账户的密钥。'}
          </p>
          <pre>{`curl "\${BASE_URL%/}/api/status"${publicStatus ? '' : ' -H "Authorization: Bearer $NEW_API_KEY"'}`}</pre>
          {!!cfg.public_paths.length && (
            <p>
              以下接口可通过有效链接发送免密钥的 GET 请求，按 IP 限流，不扣会员及路径次数：
              <code>{cfg.public_paths.join('、')}</code>。提供密钥时按普通请求计数。
            </p>
          )}
          <h3>查询余额</h3>
          <p>
            使用同账户密钥获取最新余额。<code>data.total_available</code> 是密钥剩余额度，
            <code>data.unlimited_quota</code> 为真表示密钥不限额。仅当密钥有账户额度查询权限时，
            才会返回账户余额 <code>data.user_quota.total_available</code>。
            {cfg.balance_exempt ? '查询不扣会员和路径次数。' : '查询计入会员和路径次数。'}
          </p>
          <pre>{`curl "\${BASE_URL%/}/api/usage/token/" -H "Authorization: Bearer $NEW_API_KEY"`}</pre>
          {(cfg.balance_exempt || cfg.public_paths.length > 0) && (
            <p>
              {cfg.balance_exempt && cfg.public_paths.length > 0
                ? '免密钥查询与余额查询共用限额'
                : cfg.balance_exempt ? '余额查询限额' : '免密钥查询限额'}
              ：每个 IP 每分钟最多 {cfg.read_rpm_per_ip} 次。
            </p>
          )}
        </>
      )}
      <h3>管理链接</h3>
      <p>
        自定义前缀占用一个链接名额，访问不同接口不额外占用名额。重置或删除后，使用这条链接的所有客户端都需要更换地址。只有开通账户额度查询权限的密钥可以管理链接。
      </p>
      <h3>会员等级与请求上限</h3>
      <TierTable tiers={cfg.tiers} />
      <p>
        等级按账户累计消费计算。普通请求每次通过鉴权计一次，流式请求和实时连接按建立连接的次数计算。
        所有链接和密钥共享额度，按北京时间整分钟和每日零点重置。路径限额和账户总限额同时生效。超限时请按响应头
        Retry-After 指定的秒数等待后再试。
      </p>
      {version && (
        <>
          <h3>流式响应与实时连接</h3>
          <p>
            SSE 无需额外配置。使用 WebSocket 时，将地址中的 <code>https://</code> 替换为 <code>wss://</code>，例如{' '}
            <code>{`wss://${new URL(cfg.public_url).host}/myapp${version}/realtime`}</code>。通过{' '}
            <code>Authorization</code> 请求头或 WebSocket 子协议传递密钥，任选其一。
          </p>
        </>
      )}
      <Button variant="contained" href="/">
        前往验证账户
      </Button>
    </article>
  )
}

export async function logout(role: string) {
  try {
    await api(`${role}/logout`, {})
  } catch (e) {
    if (!(e instanceof Failure && e.status === 401)) throw e
  }
  location.replace(role === 'user' ? '/' : '/admin')
}

export function Dashboard({ cfg }: { cfg: Config }) {
  const [data, setData] = useState<Me>()
  const [error, setError] = useState('')
  const fail = (e: Error) => {
    if (e instanceof Failure && e.status === 401) location.replace('/')
    else {
      if (e instanceof Failure && e.status === 403) setData(undefined)
      setError(e.message)
    }
  }
  useEffect(() => {
    let live = true
    const refresh = async () => {
      if (document.hidden) return
      try {
        const current = await api<Me>('user/me')
        if (live) {
          setData(current)
          setError('')
        }
      } catch (e) {
        if (live) fail(e as Error)
      }
    }
    refresh()
    const timer = setInterval(refresh, 30000)
    document.addEventListener('visibilitychange', refresh)
    return () => {
      live = false
      clearInterval(timer)
      document.removeEventListener('visibilitychange', refresh)
    }
  }, [cfg.revision])
  const p = data?.profile
  return (
    <section className="page narrow">
      <div className="row">
        <h2>加速控制台</h2>
        <Button onClick={() => logout('user').catch(fail)}>退出登录</Button>
      </div>
      {error && <Alert severity="error">{error}</Alert>}
      {!data && !error && <CircularProgress />}
      {p && data && (
        <>
          <Paper className="card" elevation={0}>
            <div className="row">
              <span className="account-id">New API 账户 · {p.uid}</span>
              <span className={'state' + (p.eligible ? ' ready' : '')}>
                {p.eligible ? '已开通' : p.used === null ? '待验证' : '待开通'}
              </span>
            </div>
            <h2>
              {p.eligible ? '专属加速地址' : p.used === null ? '需要账户额度查询权限' : '暂未达到开通条件'}
            </h2>
            {p.eligible ? (
              <p>将下方地址填入客户端的 Base URL，系统会自动匹配接口路径。请使用同一账户的有效密钥。</p>
            ) : (
              p.used !== null && (
                <p>
                  累计消费 {money(p.used / cfg.unit)}，开通所需金额为 {money(cfg.minimum)}。
                </p>
              )
            )}
            {p.eligible ? (
              <Links key={cfg.revision} cfg={cfg} profile={p} update={setData} fail={fail} />
            ) : p.used === null ? (
              <p>请在 New API 的令牌设置中开启账户额度查询权限，或使用已有该权限的密钥重新验证。</p>
            ) : (
              <>
                <LinearProgress
                  sx={{ my: 2 }}
                  aria-label="开通进度"
                  variant="determinate"
                  value={Math.min(100, (p.used / cfg.unit / cfg.minimum) * 100)}
                />
                <p>
                  还需消费 {money((cfg.minimum * cfg.unit - p.used) / cfg.unit)}
                  。达到开通条件后，请重新验证账户。
                </p>
              </>
            )}
            {!p.eligible && (
              <Button href="/" sx={{ mt: 2 }} variant="contained">
                重新验证账户
              </Button>
            )}
          </Paper>
          {p.balance && (
            <Paper className="card balances" elevation={0}>
              <div className="row">
                <h3>余额概览</h3>
                <Button size="small" href="/">重新验证并更新</Button>
              </div>
              <dl className="balance-values">
                <div>
                  <dt>密钥余额</dt>
                  <dd>
                    {p.balance.unlimited ? '不限额' : p.balance.token == null ? '暂不可用' : money(p.balance.token / cfg.unit)}
                  </dd>
                </div>
                <div>
                  <dt>账户余额</dt>
                  <dd>{p.balance.account == null ? (p.used == null ? '无查询权限' : '暂不可用') : money(p.balance.account / cfg.unit)}</dd>
                </div>
              </dl>
              <p>余额更新于 {date(p.balance.checked_at)}。密钥额度与账户余额不可相加。</p>
            </Paper>
          )}
          {p.membership && (
            <MemberCard member={p.membership} cfg={cfg} used={p.used} override={p.rpm !== null} />
          )}
          {p.eligible && <BoostSummary profile={p} />}
          {p.eligible && <Billing fail={fail} />}
          {p.eligible && data.stats && <Metrics stats={data.stats} />}
        </>
      )}
    </section>
  )
}

export function Home({ cfg }: { cfg: Config }) {
  const [key, setKey] = useState('')
  const [show, setShow] = useState(false)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [offer, setOffer] = useState<Activation>()
  const [consent, setConsent] = useState(false)
  async function login(activation?: Activation) {
    if (busy || (activation && !consent)) return
    setBusy(true)
    setError('')
    try {
      if (activation) {
        await api('user/activate', { key: key.trim(), challenge: activation.challenge, consent: true })
      } else await api('user/login', { key: key.trim() })
      setKey('')
      location.assign('/dashboard')
    } catch (e) {
      setConsent(false)
      setOffer(e instanceof Failure ? e.activation : undefined)
      if (!(e instanceof Failure && e.activation)) setError((e as Error).message)
      setBusy(false)
    }
  }
  return (
    <>
      <section className="hero">
        <div className="hero-copy">
          <div className="kicker">
            <i />
            New API ·{' '}
            <code>
              {cfg.forwarding
                .filter((r) => r.enabled)
                .map((r) => r.path)
                .join(' · ')}
            </code>
          </div>
          <h1>
            API 访问<span>加速</span>
          </h1>
          <p>
            将客户端的 Base URL 替换为专属加速地址。
            <br />
            现有 API 密钥、模型权限和计费规则保持不变。
          </p>
          <Train />
        </div>
        <Paper elevation={0} className="card verify">
          <div className="key-icon">
            <Key />
          </div>
          <h2>获取加速地址</h2>
          <p>
            {cfg.minimum ? (
              <>
                账户累计消费满 <b>{money(cfg.minimum)}</b> 即可开通。
              </>
            ) : (
              '验证 New API 账户后即可开通。'
            )}
            <br />
            已开通的账户可直接查询专属地址。
          </p>
          <form
            onSubmit={(e) => {
              e.preventDefault()
              login()
            }}
          >
            <label htmlFor="apikey">API 密钥</label>
            <TextField
              id="apikey"
              autoComplete="off"
              type={show ? 'text' : 'password'}
              disabled={busy}
              placeholder="请输入以 sk- 开头的密钥"
              value={key}
              onChange={(e) => setKey(e.target.value)}
              required
              slotProps={{
                input: {
                  endAdornment: (
                    <InputAdornment position="end">
                      <IconButton aria-label={show ? '隐藏密钥' : '显示密钥'} onClick={() => setShow(!show)}>
                        {show ? <Hide /> : <Eye />}
                      </IconButton>
                    </InputAdornment>
                  ),
                },
              }}
            />
            {error && <Alert severity="error">{error}</Alert>}
            <Button
              type="submit"
              className="primary"
              size="large"
              variant="contained"
              disabled={busy}
              endIcon={!busy && <Arrow />}
            >
              {busy ? '正在验证账户…' : '验证账户'}
            </Button>
          </form>
          <div className="privacy">
            <Lock fontSize="inherit" />
            不保存密钥明文，激活调用需单独确认。
          </div>
        </Paper>
        <Dialog open={!!offer} fullWidth maxWidth="xs" onClose={() => !busy && setOffer(undefined)}>
          <DialogTitle>新密钥尚未激活</DialogTitle>
          <DialogContent>
            <p>暂时无法确认密钥所属的账户。你可以自行在 New API 调用一次，或授权本站代为发送一次测试请求。</p>
            <div className="activation-terms">
              <b>本次激活条款</b>
              <p>
                模型：<code>{offer?.model}</code>
              </p>
              <p>
                仅发送一次「hi」，请求最多输出 1 token。输入和输出可能产生费用，按 New API
                的实际计费规则扣除。
              </p>
              <p>
                本站不会盗用密钥，不保存密钥明文。仅用于账户验证、用量查询、本次授权激活及你发起的转发请求。
              </p>
              <p>激活不代表达到开通门槛。24 小时内不会重复提交。</p>
            </div>
            <FormControlLabel
              control={
                <Checkbox checked={consent} disabled={busy} onChange={(_, checked) => setConsent(checked)} />
              }
              label="我已阅读条款，同意本次调用及可能产生的费用"
            />
          </DialogContent>
          <DialogActions>
            <Button disabled={busy} onClick={() => setOffer(undefined)}>
              暂不激活
            </Button>
            <Button variant="contained" disabled={busy || !consent} onClick={() => login(offer)}>
              {busy ? '正在激活…' : '确认自动激活'}
            </Button>
          </DialogActions>
        </Dialog>
      </section>
      <section className="faq levels">
        <div>
          <h2>会员权益</h2>
          <p>
            按账户累计消费自动定级
            <br />
            所有密钥共享请求次数
          </p>
        </div>
        <TierTable tiers={cfg.tiers} />
      </section>
      <section className="faq">
        <h2>常见问题</h2>
        <div>
          <details>
            <summary>开通条件如何计算？</summary>
            <p>
              系统按 New API
              账户的累计消费金额判断开通资格，统计范围包括该账户下的所有密钥。若无法查询金额，请在 New API
              的令牌设置中开启账户额度查询权限，再验证账户。
            </p>
          </details>
          <details>
            <summary>同一账户的多个密钥能否共用加速地址？</summary>
            <p>
              可以。账户下的有效密钥共用所有可用链接与请求额度。新密钥没有调用记录时，可以自行调用或选择自动激活。
            </p>
          </details>
          <details>
            <summary>如何配置客户端？</summary>
            <p>
              将专属地址填入客户端的 Base URL 字段即可。接口版本由请求自动匹配，无需为不同版本创建链接。
              <a href="/docs">查看接入指南 →</a>
            </p>
          </details>
        </div>
      </section>
    </>
  )
}
