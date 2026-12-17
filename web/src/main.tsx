import { lazy, Suspense, useEffect, useMemo, useState } from 'react'
import { createRoot } from 'react-dom/client'
import {
  Alert,
  Button,
  CircularProgress,
  CssBaseline,
  IconButton,
  ThemeProvider,
  createTheme,
} from '@mui/material'
import Moon from '@mui/icons-material/DarkModeOutlined'
import Sun from '@mui/icons-material/LightModeOutlined'
import { api, type Config } from './api'
import { Announcement, brandPalette, defaultBrand, Wordmark } from './Brand'
import { Home, Dashboard, Docs } from './User'
import '@fontsource-variable/jetbrains-mono'
import '@fontsource-variable/noto-sans'
import '@fontsource-variable/noto-sans-sc'
import './styles.css'

const Admin = lazy(() => import('./Admin'))
const path = location.pathname
function App() {
  const [config, setConfig] = useState<Config>()
  const [error, setError] = useState('')
  const [dark, setDark] = useState(localStorage.getItem('theme') === 'dark')
  const brand = config?.branding ?? defaultBrand
  const palette = useMemo(() => brandPalette(brand.color, dark), [brand.color, dark])
  const theme = useMemo(
    () =>
      createTheme({
        palette: {
          mode: dark ? 'dark' : 'light',
          primary: { main: palette.accent, contrastText: dark ? '#0e1728' : '#ffffff' },
          background: { default: dark ? '#0e1728' : '#f6f9ff', paper: dark ? '#152238' : '#ffffff' },
          text: { primary: dark ? '#eff6ff' : '#122545', secondary: dark ? '#b4c4dc' : '#506483' },
        },
        shape: { borderRadius: 12 },
        typography: {
          fontFamily: '"Noto Sans Variable", "Noto Sans SC Variable", "Noto Sans", "PingFang SC", sans-serif',
          button: { textTransform: 'none', fontWeight: 600 },
        },
        components: {
          MuiButton: { defaultProps: { disableElevation: true } },
          MuiTextField: { defaultProps: { fullWidth: true } },
        },
      }),
    [dark, palette],
  )
  useEffect(() => {
    const title = { '/docs': '接入指南', '/admin': '管理后台', '/dashboard': '加速控制台' }[path]
    document.title = `${brand.name} · ${title || 'New API 专属加速'}`
    document.querySelector('meta[name="theme-color"]')?.setAttribute('content', brand.color)
    if (!brand.logo) return
    const icon = document.createElement('link')
    icon.rel = 'icon'
    icon.href = brand.logo
    document.head.append(icon)
    return () => icon.remove()
  }, [brand.name, brand.color, brand.logo])
  useEffect(() => {
    let live = true
    let stream: EventSource | undefined
    let fallback: number | undefined
    const apply = (cfg: Config) => {
      if (live) setConfig((old) => (old && old.revision > cfg.revision ? old : cfg))
    }
    const refresh = () => {
      if (!document.hidden)
        api<Config>('config')
          .then(apply)
          .catch(() => {})
    }
    api<Config>('config')
      .then((cfg) => {
        if (!live) return
        const entry = new URL(cfg.public_url)
        if (
          location.protocol === 'http:' &&
          entry.protocol === 'https:' &&
          entry.hostname === location.hostname
        ) {
          location.replace(entry.origin + location.pathname + location.search + location.hash)
          return
        }
        apply(cfg)
        document.addEventListener('visibilitychange', refresh)
        if (typeof EventSource !== 'undefined') {
          stream = new EventSource('/api/config/stream')
          stream.onmessage = (event) => {
            clearInterval(fallback)
            fallback = undefined
            apply(JSON.parse(event.data))
          }
          stream.onerror = () => {
            fallback ??= window.setInterval(refresh, 15000)
          }
        } else {
          fallback = window.setInterval(refresh, 15000)
        }
      })
      .catch((e) => setError(e.message))
    return () => {
      live = false
      stream?.close()
      clearInterval(fallback)
      document.removeEventListener('visibilitychange', refresh)
    }
  }, [])
  const toggle = () => {
    localStorage.setItem('theme', dark ? 'light' : 'dark')
    setDark(!dark)
  }
  return (
    <ThemeProvider theme={theme}>
      <CssBaseline />
      <div className={'frame' + (dark ? ' dark' : '')} style={palette.style}>
        <header>
          <nav className="wrap">
            <a href="/" className="logo" title={brand.name}>
              <Wordmark brand={brand} />
            </a>
            <a className={path === '/docs' ? 'active' : ''} href="/docs">
              接入指南
            </a>
            <IconButton onClick={toggle} aria-label="切换主题">
              {dark ? <Sun /> : <Moon />}
            </IconButton>
            {path === '/admin' && (
              <Button className="nav-btn" href="/" color="inherit">
                返回首页
              </Button>
            )}
          </nav>
        </header>
        {path !== '/admin' && <Announcement text={brand.announcement} />}
        <main className="wrap">
          {error ? (
            <Alert severity="error">{error}</Alert>
          ) : !config ? (
            <CircularProgress />
          ) : (
            <Suspense fallback={<CircularProgress />}>
              {path === '/admin' ? (
                <Admin cfg={config} />
              ) : path === '/dashboard' ? (
                <Dashboard cfg={config} />
              ) : path === '/docs' ? (
                <Docs cfg={config} />
              ) : (
                <Home cfg={config} />
              )}
            </Suspense>
          )}
        </main>
        <footer className="wrap">
          <span>© {brand.name}</span>
          <span>
            New API &nbsp;{' '}
            {config?.forwarding
              .filter((rule) => rule.enabled)
              .map((rule) => rule.path)
              .join(' · ')}
          </span>
        </footer>
      </div>
    </ThemeProvider>
  )
}
createRoot(document.getElementById('root')!).render(<App />)
