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
import Shield from '@mui/icons-material/ShieldOutlined'
import { api, type Config } from './api'
import { Home, Dashboard, Docs } from './User'
import './styles.css'

const Admin = lazy(() => import('./Admin'))
const path = location.pathname
function App() {
  const [config, setConfig] = useState<Config>()
  const [error, setError] = useState('')
  const [dark, setDark] = useState(localStorage.getItem('theme') === 'dark')
  const theme = useMemo(
    () =>
      createTheme({
        palette: {
          mode: dark ? 'dark' : 'light',
          primary: { main: dark ? '#ff8062' : '#df3d20' },
          background: { default: dark ? '#17191d' : '#f9f9f7', paper: dark ? '#22252b' : '#ffffff' },
          text: { primary: dark ? '#f2f4fa' : '#202329', secondary: dark ? '#b4b9c4' : '#646972' },
        },
        shape: { borderRadius: 12 },
        typography: {
          fontFamily: 'Inter, Arial, "PingFang SC", "Microsoft YaHei", sans-serif',
          button: { textTransform: 'none', fontWeight: 600 },
        },
        components: {
          MuiButton: { defaultProps: { disableElevation: true } },
          MuiTextField: { defaultProps: { fullWidth: true } },
        },
      }),
    [dark],
  )
  useEffect(() => {
    api<Config>('config')
      .then(setConfig)
      .catch((e) => setError(e.message))
  }, [])
  const toggle = () => {
    localStorage.setItem('theme', dark ? 'light' : 'dark')
    setDark(!dark)
  }
  return (
    <ThemeProvider theme={theme}>
      <CssBaseline />
      <div className={'frame' + (dark ? ' dark' : '')}>
        <header>
          <nav className="wrap">
            <a href="/" className="logo">
              <svg width="38" height="30" viewBox="0 0 38 30" aria-hidden>
                <path fill="#f24a26" d="M0 2h28l8 13-8 13H5l5-8h14l3-5-3-5H5z" />
                <path fill="currentColor" d="M0 12h20l2 3-2 3H4z" />
              </svg>
              UriExpress
            </a>
            <a className={path === '/docs' ? 'active' : ''} href="/docs">
              接入指南
            </a>
            <IconButton onClick={toggle} aria-label="切换主题">
              {dark ? <Sun /> : <Moon />}
            </IconButton>
            <Button
              className="nav-btn"
              href={path === '/admin' ? '/' : '/admin'}
              color="inherit"
              startIcon={<Shield />}
            >
              {path === '/admin' ? '返回首页' : '管理后台'}
            </Button>
          </nav>
        </header>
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
          <span>© UriExpress</span>
          <span>New API &nbsp; / &nbsp; v1</span>
        </footer>
      </div>
    </ThemeProvider>
  )
}
createRoot(document.getElementById('root')!).render(<App />)
