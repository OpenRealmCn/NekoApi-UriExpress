import { LinearProgress, Paper } from '@mui/material'
import Diamond from '@mui/icons-material/DiamondOutlined'
import { limit, money, type Config, type Membership, type Tier } from './api'

export function TierTable({ tiers }: { tiers: Tier[] }) {
  return (
    <table className="tier-table" aria-label="会员等级与请求上限">
      <thead>
        <tr>
          <th>等级</th>
          <th>累计消费</th>
          <th>每分钟</th>
          <th>每日</th>
          <th>
            链接数<small> / 可自定义</small>
          </th>
          <th>加量折扣</th>
        </tr>
      </thead>
      <tbody>
        {tiers.map((tier, i) => (
          <tr key={i}>
            <th scope="row">
              <span className="vip">VIP {i + 1}</span>
            </th>
            <td>{tier.minimum ? `≥ ${money(tier.minimum)}` : '无门槛'}</td>
            <td>{limit(tier.rpm)}</td>
            <td>{limit(tier.daily_limit)}</td>
            <td>
              {tier.link_limit} / {tier.custom_limit}
            </td>
            <td>{tier.discount ? `减 ${tier.discount}%` : '原价'}</td>
          </tr>
        ))}
      </tbody>
    </table>
  )
}

type Props = { member: Membership; cfg: Config; used: number | null; override: boolean }

export function MemberCard({ member: m, cfg, used, override }: Props) {
  const spent = used === null ? null : used / cfg.unit
  const progress = spent !== null && m.next ? (spent - m.minimum) / (m.next.minimum - m.minimum) : 0
  return (
    <Paper className="card membership" elevation={0}>
      <div className="row">
        <h3>
          <Diamond fontSize="small" />
          VIP {m.level}
        </h3>
        {spent !== null && (
          <span>
            累计消费 <strong>{money(spent)}</strong>
          </span>
        )}
      </div>
      {spent !== null && m.next && (
        <div className="upgrade">
          <LinearProgress
            variant="determinate"
            value={Math.min(100, Math.max(0, progress * 100))}
            aria-label="升级进度"
          />
          <p>
            再消费 {money(Math.max(0, m.next.minimum - spent))} 即可升级至 VIP {m.level + 1}
          </p>
        </div>
      )}
      <dl className="allowance">
        <div>
          <dt>每分钟上限{override && ' · 单独设置'}</dt>
          <dd>{limit(m.rpm)}</dd>
        </div>
        <div>
          <dt>今日已用 / 上限</dt>
          <dd>
            {m.daily_used.toLocaleString()} / {limit(m.daily_limit)}
          </dd>
        </div>
        <div>
          <dt>今日剩余</dt>
          <dd>{m.daily_remaining?.toLocaleString() ?? '不限'}</dd>
        </div>
      </dl>
      <p>所有密钥和加速链接共用次数，每日 00:00（北京时间）重置。</p>
    </Paper>
  )
}
