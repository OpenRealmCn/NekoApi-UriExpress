import { useState, type CSSProperties } from 'react'
import { darken, getContrastRatio, lighten, IconButton } from '@mui/material'
import Campaign from '@mui/icons-material/CampaignOutlined'
import Close from '@mui/icons-material/CloseRounded'
import type { Branding } from './api'

export const defaultBrand: Branding = { name: 'UriExpress', color: '#175cd3', logo: '', announcement: '' }
export const validColor = /^#[\da-f]{6}$/i

// Keep the original swatch in the illustration, but adjust the text and
// button shade as needed for contrast in each mode.
export function brandPalette(color: string, dark: boolean) {
  const base = validColor.test(color) ? color : defaultBrand.color
  const bg = dark ? '#152238' : '#f6f9ff'
  let accent = base
  for (let step = 1; step <= 10 && getContrastRatio(accent, bg) < 4.5; step++) {
    accent = (dark ? lighten : darken)(base, step / 10)
  }
  return {
    accent,
    style: { '--brand': base, '--accent': accent } as CSSProperties,
  }
}

export function Wordmark({ brand }: { brand: Branding }) {
  return (
    <>
      {brand.logo ? (
        <img src={brand.logo} width="36" height="36" alt="" />
      ) : (
        <svg width="38" height="30" viewBox="0 0 38 30" aria-hidden>
          <path fill="var(--accent)" d="M0 2h28l8 13-8 13H5l5-8h14l3-5-3-5H5z" />
          <path fill="currentColor" d="M0 12h20l2 3-2 3H4z" />
        </svg>
      )}
      <span>{brand.name || defaultBrand.name}</span>
    </>
  )
}

export function Announcement({ text }: { text: string }) {
  const [dismissed, dismiss] = useState(() => sessionStorage.getItem('dismissedAnnouncement'))
  if (!text || dismissed === text) return null
  return (
    <aside className="announcement" aria-label="站点公告">
      <div className="wrap">
        <Campaign fontSize="small" />
        <span role="status">{text}</span>
        <IconButton
          aria-label="关闭公告"
          size="small"
          onClick={() => {
            dismiss(text)
            sessionStorage.setItem('dismissedAnnouncement', text)
          }}
        >
          <Close fontSize="small" />
        </IconButton>
      </div>
    </aside>
  )
}
