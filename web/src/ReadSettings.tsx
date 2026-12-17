import { Alert, Checkbox, FormControlLabel, Paper, Switch, TextField } from '@mui/material'
import type { PublicEndpoints, SettingsInfo } from './api'

type Props = {
  config: PublicEndpoints
  catalog: SettingsInfo['public_catalog']
  apiEnabled: boolean
  onChange: (value: PublicEndpoints) => void
}

export default function ReadSettings({ config, catalog, apiEnabled, onChange }: Props) {
  const edit = (patch: Partial<PublicEndpoints>) => onChange({ ...config, ...patch })
  const select = (path: string, checked: boolean) => {
    const selected = new Set(config.paths)
    if (checked) selected.add(path)
    else selected.delete(path)
    edit({ paths: catalog.map((item) => item.path).filter((name) => selected.has(name)) })
  }
  return (
    <Paper className="card read-settings" elevation={0}>
      <h3>公开接口与余额查询</h3>
      <FormControlLabel
        label="允许免密钥访问公开接口"
        control={<Switch checked={config.enabled} onChange={(_, enabled) => edit({ enabled })} />}
      />
      <p>
        仅限有效专属链接下选中的 <code>GET</code> 接口。匿名查询不扣会员和路径次数。
        如果客户端提供密钥，将按普通请求验证并计数。
      </p>
      {config.enabled && (
        <>
          {!apiEnabled && <Alert severity="info">请在上方「转发路径」开启 /api，公开接口才会生效。</Alert>}
          <div className="public-options" role="group" aria-label="公开接口">
            {catalog.map(({ path, label }) => (
              <FormControlLabel
                key={path}
                label={<>{label}<code>{path}</code></>}
                control={
                  <Checkbox
                    size="small"
                    checked={config.paths.includes(path)}
                    onChange={(_, checked) => select(path, checked)}
                  />
                }
              />
            ))}
          </div>
          {!config.paths.length && <Alert severity="error">请至少选择一个公开接口，或关闭免密钥访问。</Alert>}
          <p>实际可见内容由 New API 决定。网站状态地址示例：<code>/myapp/api/status</code>。</p>
        </>
      )}
      <FormControlLabel
        label="余额查询仅按 IP 限流"
        control={<Switch checked={config.balance_exempt} onChange={(_, value) => edit({ balance_exempt: value })} />}
      />
      <p>
        查询密钥或账户余额始终需要同账户密钥，且不使用公开缓存。开启后不扣会员和路径次数，与匿名查询共用下方限额。
      </p>
      <div className="settings-grid">
        <TextField
          label="每个 IP 每分钟查询上限"
          type="number"
          size="small"
          required
          slotProps={{ htmlInput: { min: 1, max: 1000000, step: 1 } }}
          value={Number.isNaN(config.rpm_per_ip) ? '' : config.rpm_per_ip}
          onChange={(e) => edit({ rpm_per_ip: (e.target as HTMLInputElement).valueAsNumber })}
        />
        <TextField
          label="公开响应缓存（秒）"
          type="number"
          size="small"
          required
          helperText="只缓存不带参数的成功响应。填 0 关闭，最长 3600 秒。"
          slotProps={{ htmlInput: { min: 0, max: 3600, step: 1 } }}
          value={Number.isNaN(config.cache_seconds) ? '' : config.cache_seconds}
          onChange={(e) => edit({ cache_seconds: (e.target as HTMLInputElement).valueAsNumber })}
        />
      </div>
    </Paper>
  )
}
