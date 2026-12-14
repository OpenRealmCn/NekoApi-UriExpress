import { useEffect, useRef, useState } from 'react'
import Pause from '@mui/icons-material/PauseRounded'
import Play from '@mui/icons-material/PlayArrowRounded'

export default function Train() {
  const scene = useRef<HTMLDivElement>(null)
  const [paused, setPaused] = useState(false)
  const [visible, setVisible] = useState(false)
  useEffect(() => {
    let onScreen = false
    const sync = () => setVisible(onScreen && !document.hidden)
    const observer = new IntersectionObserver(([entry]) => {
      onScreen = entry.isIntersecting
      sync()
    })
    observer.observe(scene.current!)
    document.addEventListener('visibilitychange', sync)
    return () => {
      observer.disconnect()
      document.removeEventListener('visibilitychange', sync)
    }
  }, [])
  return (
    <div className="scene" ref={scene} data-running={visible && !paused}>
      <svg className="train" aria-hidden viewBox="0 0 560 236" fill="none">
        <defs>
          <linearGradient id="shell" x1="0" y1="0" x2=".28" y2="1">
            <stop stopColor="#fbfcff" />
            <stop offset=".64" stopColor="#e4e9ef" />
            <stop offset="1" stopColor="#a7b4c3" />
          </linearGradient>
          <linearGradient id="glass" x2=".2" y2="1">
            <stop stopColor="#5e7289" />
            <stop offset="1" stopColor="#192433" />
          </linearGradient>
          <linearGradient id="paint">
            <stop stopColor="var(--light)" />
            <stop offset="1" stopColor="var(--paint)" />
          </linearGradient>
          <linearGradient id="sun" x2=".25" y2="1">
            <stop stopColor="var(--light)" />
            <stop offset="1" stopColor="var(--accent)" />
          </linearGradient>
          <clipPath id="windows">
            <path d="m264 111 245-57-4 10-245 64-27 1Z" />
          </clipPath>
          <pattern id="dots" width="7" height="7" patternUnits="userSpaceOnUse">
            <circle cx="2" cy="2" r="1" fill="currentColor" opacity=".21" />
          </pattern>
        </defs>
        <circle className="orbit" cx="345" cy="100" r="89" fill="url(#dots)" />
        <circle cx="345" cy="100" r="71" fill="url(#sun)" />
        <g fill="var(--land)">
          <path className="cloud" d="M49 65h93c0-6-8-10-18-10-6-20-43-19-49 1-15-3-25 2-26 9Z" />
          <path className="cloud distant" d="M400 25h73c-3-6-10-7-18-7-7-16-30-11-35 1-9-2-15 1-20 6Z" />
        </g>
        <g className="skyline" fill="var(--light)" opacity=".42">
          <path d="M-84 164V95h11V82h4v13h10v50h14v-36h16V78h13v72H0V98h12V84h9v14h9v48h18V108h18v46h20V89h8V70h3v19h9v65h16v-36h29v-15h15v60Z" />
        </g>
        <path d="m0 164 130-53 35 5 98-52 47 30 23-6 124-56 27 9 74-22v130L0 202Z" fill="var(--land)" />
        <g stroke="currentColor" opacity=".12">
          <path d="M5 164 130 111 165 116 263 64 310 94 333 88 457 32 484 41 558 19M76 158 219 111 292 136 468 65 555 99" />
          <path className="wind" d="M55 92h125M111 82h117M439 13h100M493 23h67" />
        </g>
        <path d="M29 228 527 69M139 233 560 84" stroke="var(--accent)" strokeWidth="3" />
        <path d="M11 216 521 62M199 224 540 104" stroke="currentColor" opacity=".42" />
        <path d="M100 206 518 82M67 184 268 131M240 210 517 113" stroke="var(--light)" strokeWidth="1.8" />
        <g strokeLinecap="round">
          <path className="rail" d="m5 236 92-29.5" stroke="white" strokeWidth="2.5" />
          <path className="rail fast" d="m43 246 64-22" stroke="var(--light)" strokeWidth="3" />
          <path className="rail late" d="m-30 202 81-24" stroke="var(--accent)" strokeWidth="2" />
        </g>
        <g className="carriage">
          <g className="journey">
            <path d="M464 49 531 44 494 71 176 189 103 199Z" fill="#273141" />
            <path
              d="M95 191Q90 173 178 127L236 93Q247 86 266 82L519 31 501 77 180 185Q102 208 95 191Z"
              fill="url(#shell)"
              stroke="#8793a4"
              strokeWidth="1.2"
            />
            <path
              d="M107 169Q138 143 182 123L237 93Q243 89 266 82L519 31 513 46 269 100Q226 132 107 169Z"
              fill="url(#paint)"
            />
            <path d="M160 138Q190 113 227 103L257 98 211 126Q179 132 160 138Z" fill="url(#glass)" />
            <path d="m168 134 48-24 23-6-38 21Z" fill="#91acc3" opacity=".5" />
            <path d="M97 180Q87 207 183 174L507 72 500 82 171 190Q88 211 97 180Z" fill="var(--paint)" />
            <path d="m264 111 245-57-4 10-245 64-27 1Z" fill="url(#glass)" />
            <g clipPath="url(#windows)">
              <path
                className="shine"
                d="m145 40h44l-32 100h-44zm58 0h12l-32 100h-12Z"
                fill="white"
                opacity=".52"
              />
            </g>
            {Array.from({ length: 13 }, (_, i) => (
              <path key={i} d={`M${275 + i * 18} ${106 - i * 4.17}l-5 20`} stroke="#e9edf3" strokeWidth="5" />
            ))}
            <path d="M103 174q3-6 17-10l-5 9-11 4zm29-6 33-15-10 12-26 8Z" fill="white" stroke="#778798" />
          </g>
        </g>
        <path
          className="trail"
          d="M314 67 517 22M348 133 559 67M378 136 548 88"
          stroke="var(--light)"
          strokeWidth="2"
        />
      </svg>
      <button
        className="motion-toggle"
        type="button"
        onClick={() => setPaused(!paused)}
        aria-label={paused ? '播放列车动画' : '暂停列车动画'}
      >
        {paused ? <Play fontSize="inherit" /> : <Pause fontSize="inherit" />}
      </button>
    </div>
  )
}
