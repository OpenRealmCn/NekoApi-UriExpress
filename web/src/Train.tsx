export default function Train() {
  return (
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
          <stop stopColor="#ff6332" />
          <stop offset="1" stopColor="#ed3815" />
        </linearGradient>
        <pattern id="dots" width="7" height="7" patternUnits="userSpaceOnUse">
          <circle cx="2" cy="2" r="1" fill="currentColor" opacity=".21" />
        </pattern>
      </defs>
      <circle cx="345" cy="100" r="89" fill="url(#dots)" />
      <circle cx="345" cy="100" r="71" fill="#ff5932" />
      <path d="m0 164 130-53 35 5 98-52 47 30 23-6 124-56 27 9 74-22v130L0 202Z" fill="var(--land)" />
      <g stroke="currentColor" opacity=".12">
        <path d="M5 164 130 111 165 116 263 64 310 94 333 88 457 32 484 41 558 19M76 158 219 111 292 136 468 65 555 99" />
        <path d="M55 92h125M111 82h117M439 13h100M493 23h67" />
      </g>
      <path d="M29 228 527 69M139 233 560 84" stroke="#ee4925" strokeWidth="3" />
      <path d="M11 216 521 62M199 224 540 104" stroke="currentColor" opacity=".42" />
      <path d="M100 206 518 82M67 184 268 131M240 210 517 113" stroke="#fa5d31" strokeWidth="1.8" />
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
      <path d="M97 180Q87 207 183 174L507 72 500 82 171 190Q88 211 97 180Z" fill="#e9411d" />
      <path d="m264 111 245-57-4 10-245 64-27 1Z" fill="url(#glass)" />
      {Array.from({ length: 13 }, (_, i) => (
        <path key={i} d={`M${275 + i * 18} ${106 - i * 4.17}l-5 20`} stroke="#e9edf3" strokeWidth="5" />
      ))}
      <path d="M103 174q3-6 17-10l-5 9-11 4zm29-6 33-15-10 12-26 8Z" fill="white" stroke="#778798" />
      <path d="M314 67 517 22M348 133 559 67M378 136 548 88" stroke="#fb6744" strokeWidth="2" />
    </svg>
  )
}
