import type { Stats } from './api'
export default function Metrics({ stats }: { stats: Stats }) {
  return (
    <section>
      <div className="row metric-label">
        <h3>访问鉴权</h3>
        <span>最近 24 小时</span>
      </div>
      <div className="metrics">
        <div>
          鉴权次数<strong>{stats.total.toLocaleString()} 次</strong>
        </div>
        <div>
          鉴权通过率
          <strong>{stats.total ? `${((stats.passed / stats.total) * 100).toFixed(1)}%` : '—'}</strong>
        </div>
        <div>
          平均鉴权耗时<strong>{stats.total ? `${Math.round(stats.latency)} ms` : '—'}</strong>
        </div>
      </div>
    </section>
  )
}
