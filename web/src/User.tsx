import { useEffect, useState } from 'react'
import {
  Alert,
  Button,
  CircularProgress,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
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
import Copy from '@mui/icons-material/ContentCopyRounded'
import Check from '@mui/icons-material/CheckRounded'
import { api, date, Failure, money, type Config, type Me } from './api'
import { MemberCard, TierTable } from './Membership'
import Metrics from './Stats'
import Train from './Train'

export function Docs({ cfg }: { cfg: Config }) {
  return (
    <article className="page narrow">
      <h2>接入指南</h2>
      <p>专属地址用于配置客户端。直接在浏览器中打开会显示本指南，连接是否成功请在客户端验证。</p>
      <h3>1. 获取专属地址</h3>
      <p>
        在首页输入 New API 的 API 密钥并验证账户。
        {cfg.minimum > 0 &&
          `首次开通需要密钥具备账户额度查询权限，且账户累计消费达到 ${money(cfg.minimum)}。`}
        验证通过后，在控制台复制加速地址。
      </p>
      <h3>2. 配置客户端</h3>
      <p>
        将完整地址填入客户端的 Base URL，沿用原有的 API Key 和模型名称。 如果客户端会自动添加
        /v1，请去掉地址末尾的 /v1。
      </p>
      <pre>
        {cfg.public_url}/{'<专属路径>'}/v1
      </pre>
      <h3>3. 验证连接</h3>
      <p>
        在客户端刷新模型列表。也可以将环境变量 BASE_URL 和 NEW_API_KEY 分别设为完整加速地址（含
        /v1）和同一账户的密钥， 再执行以下命令。返回模型列表即表示接入成功。
      </p>
      <pre>{'curl "$BASE_URL/models" -H "Authorization: Bearer $NEW_API_KEY"'}</pre>
      <h3>会员等级与请求上限</h3>
      <TierTable tiers={cfg.tiers} />
      <p>
        等级按账户累计消费计算。每次通过鉴权计一次，流式请求和实时连接按建立连接的次数计算。
        所有密钥共享额度，按北京时间整分钟和每日零点重置。超限时请按响应头 Retry-After 指定的秒数等待后再试。
      </p>
      <h3>流式响应与实时连接</h3>
      <p>
        SSE 无需额外配置。使用 WebSocket 时，将地址中的 https:// 替换为 wss://，并在末尾添加 /realtime。通过
        Authorization 请求头或 WebSocket 子协议传递密钥，任选其一。
      </p>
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
  const [confirm, setConfirm] = useState(false)
  const [copied, setCopied] = useState(false)
  const [busy, setBusy] = useState(false)
  const fail = (e: Error) => {
    if (e instanceof Failure && e.status === 401) location.replace('/')
    else {
      if (e instanceof Failure && e.status === 403) setData(undefined)
      setError(e.message)
    }
  }
  useEffect(() => {
    if (busy) return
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
  }, [cfg.revision, busy])
  useEffect(() => {
    if (!copied) return
    const timer = setTimeout(() => setCopied(false), 2200)
    return () => clearTimeout(timer)
  }, [copied])
  const reset = async () => {
    setBusy(true)
    setError('')
    try {
      setData(await api<Me>('user/reset', {}))
      setCopied(false)
    } catch (e) {
      fail(e as Error)
    } finally {
      setBusy(false)
      setConfirm(false)
    }
  }
  const p = data?.profile
  const cooldown = p?.next_reset && Date.parse(p.next_reset) > Date.now()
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
              <p>将地址填入客户端的 Base URL，使用原有 API 密钥刷新模型列表即可验证连接。</p>
            ) : (
              p.used !== null && (
                <p>
                  累计消费 {money(p.used / cfg.unit)}，开通所需金额为 {money(cfg.minimum)}。
                </p>
              )
            )}
            {p.base_url ? (
              <>
                <div className="copybox">
                  <code>{p.base_url}</code>
                  <Button
                    startIcon={copied ? <Check className="check-in" /> : <Copy />}
                    onClick={async () => {
                      try {
                        await navigator.clipboard.writeText(p.base_url)
                        setCopied(true)
                      } catch {
                        setError('自动复制失败，请选中加速地址并手动复制。')
                      }
                    }}
                  >
                    {copied ? '已复制' : '复制'}
                  </Button>
                </div>
                <div className="row">
                  <Button href="/docs">接入指南</Button>
                  <Button color="inherit" disabled={!!cooldown} onClick={() => setConfirm(true)}>
                    重置地址
                  </Button>
                </div>
                {cooldown && <p>下次可重置时间：{date(p.next_reset!)}</p>}
              </>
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
          {p.membership && (
            <MemberCard member={p.membership} cfg={cfg} used={p.used} override={p.rpm !== null} />
          )}
          {p.eligible && <Metrics stats={data.stats} />}
          <Dialog open={confirm} onClose={() => setConfirm(false)}>
            <DialogTitle>确认重置加速地址？</DialogTitle>
            <DialogContent>
              原地址将立即失效。请在所有已接入的客户端中更新 Base URL。
              {cfg.cooldown_hours > 0 && `重置后 ${cfg.cooldown_hours} 小时内无法再次重置。`}
            </DialogContent>
            <DialogActions>
              <Button onClick={() => setConfirm(false)}>取消</Button>
              <Button color="error" disabled={busy} onClick={reset}>
                确认重置
              </Button>
            </DialogActions>
          </Dialog>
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
  async function login() {
    setBusy(true)
    setError('')
    try {
      await api('user/login', { key: key.trim() })
      location.assign('/dashboard')
    } catch (e) {
      setError((e as Error).message)
      setBusy(false)
    }
  }
  return (
    <>
      <section className="hero">
        <div className="hero-copy">
          <div className="kicker">
            <i />
            New API v1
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
            密钥用于验证账户和查询用量，不保存明文。
          </div>
        </Paper>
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
              可以。每个账户分配一个专属地址，仅限该账户的有效密钥使用。若新密钥无法通过验证，请先使用该密钥在
              New API 完成一次调用。
            </p>
          </details>
          <details>
            <summary>如何配置客户端？</summary>
            <p>
              将专属地址完整填入客户端的 Base URL 字段。地址已包含 /v1，无需重复添加。
              <a href="/docs">查看接入指南 →</a>
            </p>
          </details>
        </div>
      </section>
    </>
  )
}
