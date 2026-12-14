import { useRef, useState } from 'react'
import { Alert, Button, Paper, TextField, useTheme } from '@mui/material'
import Upload from '@mui/icons-material/FileUploadOutlined'
import Campaign from '@mui/icons-material/CampaignOutlined'
import { brandPalette, defaultBrand, validColor, Wordmark } from './Brand'
import type { Branding } from './api'

const swatches = ['#175cd3', '#6741d9', '#b82365', '#c15015', '#047065', '#263754']

async function prepareLogo(file: File) {
  if (!['image/png', 'image/jpeg', 'image/webp'].includes(file.type) || file.size > 5 * 1024 * 1024)
    throw new Error('请选择不超过 5 MB 的 PNG、JPG 或 WebP 图片。')
  const image = await createImageBitmap(file).catch(() => {
    throw new Error('图片无法打开，请换一张再试。')
  })
  try {
    const canvas = document.createElement('canvas')
    for (const size of [192, 144, 112]) {
      const scale = Math.min(1, size / Math.max(image.width, image.height))
      canvas.width = Math.max(1, Math.round(image.width * scale))
      canvas.height = Math.max(1, Math.round(image.height * scale))
      const context = canvas.getContext('2d')!
      context.imageSmoothingQuality = 'high'
      context.drawImage(image, 0, 0, canvas.width, canvas.height)
      const logo = canvas.toDataURL('image/png')
      if (logo.length <= 128 * 1024) return logo
    }
    throw new Error('图片压缩后仍过大，请换一张再试。')
  } finally {
    image.close()
  }
}

type Props = {
  brand: Branding
  edit: (patch: Partial<Branding>) => void
  uploading: boolean
  setUploading: (busy: boolean) => void
}

export default function BrandEditor({ brand, edit, uploading, setUploading }: Props) {
  const [error, setError] = useState('')
  const input = useRef<HTMLInputElement>(null)
  const theme = useTheme()
  const palette = brandPalette(brand.color, theme.palette.mode === 'dark')
  const upload = async (file: File) => {
    setError('')
    setUploading(true)
    try {
      edit({ logo: await prepareLogo(file) })
    } catch (e) {
      setError((e as Error).message)
    } finally {
      setUploading(false)
    }
  }
  return (
    <Paper className="card" elevation={0}>
      <h3>站点品牌</h3>
      <p>编辑时可预览效果，保存后同步到已打开的页面。</p>
      <div className="brand-editor">
        <div className="brand-controls">
          <TextField
            label="站点名称"
            required
            value={brand.name}
            slotProps={{ htmlInput: { maxLength: 32 } }}
            onChange={(e) => edit({ name: e.target.value })}
          />
          <div>
            <div className="logo-actions">
              <input
                hidden
                ref={input}
                aria-label="选择 Logo"
                type="file"
                accept="image/png,image/jpeg,image/webp"
                onChange={(e) => {
                  const file = e.target.files?.[0]
                  e.target.value = ''
                  if (file) upload(file)
                }}
              />
              <Button
                startIcon={<Upload />}
                variant="outlined"
                disabled={uploading}
                onClick={() => input.current?.click()}
              >
                {uploading ? '正在处理…' : brand.logo ? '更换 Logo' : '上传 Logo'}
              </Button>
              {brand.logo && (
                <Button
                  disabled={uploading}
                  onClick={() => {
                    edit({ logo: '' })
                    setError('')
                  }}
                >
                  恢复默认图标
                </Button>
              )}
            </div>
            <p>推荐正方形 PNG、JPG 或 WebP，最大 5 MB。</p>
            {error && <Alert severity="error">{error}</Alert>}
          </div>
          <div className="brand-colors">
            <TextField
              size="small"
              label="主题颜色"
              value={brand.color}
              required
              error={!validColor.test(brand.color)}
              placeholder="#175cd3"
              slotProps={{ htmlInput: { pattern: '#[0-9a-fA-F]{6}', maxLength: 7 } }}
              onChange={(e) => edit({ color: e.target.value })}
            />
            <input
              aria-label="自定义颜色"
              type="color"
              value={validColor.test(brand.color) ? brand.color : defaultBrand.color}
              onChange={(e) => edit({ color: e.target.value })}
            />
            <div className="swatches">
              {swatches.map((color) => (
                <button
                  key={color}
                  type="button"
                  aria-label={`使用 ${color}`}
                  aria-pressed={color === brand.color.toLowerCase()}
                  style={{ background: color }}
                  onClick={() => edit({ color })}
                />
              ))}
            </div>
          </div>
          <TextField
            label="站点公告"
            multiline
            minRows={2}
            value={brand.announcement}
            slotProps={{ htmlInput: { maxLength: 240 } }}
            helperText={`留空隐藏 · ${brand.announcement.length}/240`}
            onChange={(e) => edit({ announcement: e.target.value })}
          />
        </div>
        <div className="brand-preview" style={palette.style} aria-label="品牌预览">
          <div className="logo">
            <Wordmark brand={brand} />
          </div>
          {brand.announcement.trim() && (
            <div className="preview-notice">
              <Campaign fontSize="small" />
              {brand.announcement}
            </div>
          )}
          <strong>
            API 访问<span>加速</span>
          </strong>
          <span className="preview-button">验证账户</span>
        </div>
      </div>
    </Paper>
  )
}
