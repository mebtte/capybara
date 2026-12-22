// 设备和路由器用同一套线条和底色, 两端文字提供实际的测速范围.
function Device() {
  return (
    <svg viewBox="0 0 112 80" aria-hidden="true" stroke="currentColor" strokeWidth="2.6" strokeLinejoin="round">
      <rect x="13" y="11" width="79" height="54" rx="6" fill="var(--default)" />
      <rect x="19" y="17" width="67" height="42" rx="2" fill="var(--surface)" stroke="none" />
      <circle cx="38" cy="31" r="7" fill="var(--warning)" stroke="none" />
      <path d="M19 53Q36 41 51 42T86 29V59H19Z" fill="var(--success)" opacity=".3" stroke="none" />
      <path d="M19 40Q35 42 56 51T86 51V59H19Z" fill="var(--success)" opacity=".66" stroke="none" />
      <path d="M6 65H99Q98 72 91 72H14Q7 72 6 65Z" fill="var(--surface)" />
      <path d="M42 65H61" strokeWidth="4" strokeLinecap="round" />
      <rect x="78" y="30" width="25" height="43" rx="5" fill="var(--surface)" />
      <path d="M86 34H95M88 68H93" strokeLinecap="round" />
    </svg>
  );
}

function Router() {
  return (
    <svg viewBox="0 0 112 80" aria-hidden="true" stroke="currentColor" strokeWidth="2.6" strokeLinejoin="round">
      <g fill="var(--default)">
        <rect x="19" y="10" width="6" height="42" rx="3" transform="rotate(-8 22 52)" />
        <rect x="87" y="10" width="6" height="42" rx="3" transform="rotate(8 90 52)" />
        <path d="M11 53L24 38H88L101 53Z" />
      </g>
      <path d="M23 70H30M82 70H89" strokeLinecap="round" strokeWidth="5" />
      <rect x="10" y="50" width="92" height="19" rx="6" fill="var(--surface)" />
      <path d="M22 59.5h.1m9 0h.1m9 0h.1" stroke="var(--success)" strokeWidth="5" strokeLinecap="round" />
      <path d="M78 59.5h10" strokeLinecap="round" />
      <path d="M39 15Q56 1 73 15M46 22Q56 14 66 22M55.5 29H56.5" fill="none"
        stroke="var(--success)" strokeLinecap="round" strokeWidth="4" />
    </svg>
  );
}

export function SpeedRoute({ hostname }: { hostname: string }) {
  return (
    <div className="speed-route">
      <div className="speed-peer"><Device />当前设备</div>
      <span className="speed-link" />
      <span className="speed-link" />
      <div className="speed-peer"><Router /><bdi>{hostname}</bdi></div>
    </div>
  );
}
