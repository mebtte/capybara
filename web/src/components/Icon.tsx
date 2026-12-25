const icons = {
  cloud: <path d="M7 18a5 5 0 0 1-1.2-9.85A7 7 0 0 1 19 9.7 4.3 4.3 0 0 1 18 18Z"/>,
  terminal: <><rect x="2.5" y="4" width="19" height="16" rx="2.5"/><path d="m7 9 3 3-3 3m6 0h4"/></>,
  back: <path d="M20 12H4m7-7-7 7 7 7"/>,
  play: <path d="M6 4.5v15l13-7.5z"/>,
  trash: <path d="M3 6h18M9 6V3h6v3m4 0-1 15H6L5 6m5 4v7m4-7v7"/>,
  logs: <><rect x="4" y="3" width="16" height="18" rx="2.5"/><path d="M8 8h8m-8 4h8m-8 4h5"/></>,
  copy: <><rect x="8" y="8" width="12" height="13" rx="2"/><path d="M15 5a2 2 0 0 0-2-2H5a2 2 0 0 0-2 2v9a2 2 0 0 0 2 2"/></>,
  speed: <path d="M3.5 18a10 10 0 1 1 17 0H3.5ZM12 14l5-6M5 12h1m6-7v1m6 6h1"/>,
  stop: <rect x="5" y="5" width="14" height="14" rx="2" fill="currentColor" stroke="none"/>,
  exchange: <path d="M8 21V3L4 7M16 3v18l4-4"/>,
  grip: <path strokeWidth="3.5" d="M8 5h.01M16 5h.01M8 12h.01M16 12h.01M8 19h.01M16 19h.01"/>,
  sortDescending: <path d="M3 5h10M3 10h7M3 15h4M17 4v16l-4-4m4 4 4-4"/>,
  download: <path d="M12 3v12m-5-5 5 5 5-5M4 15v4a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-4"/>,
  upload: <path d="M12 15V3M7 8l5-5 5 5M4 15v4a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-4"/>,
  edit: <path d="m15.5 5.5 3 3M4 20l4.5-1L20 7.5a2.12 2.12 0 0 0-3-3L5 16l-1 4Z"/>,
  devices: <><path d="M11 16H4a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2h13a2 2 0 0 1 2 2v1M7 20h4m-2-4v4"/>
    <rect x="14" y="9" width="8" height="12" rx="1.7"/><path d="M17.5 18.5h1"/></>,
  wifi: <path d="M2 8a15 15 0 0 1 20 0M5.5 11.5a10 10 0 0 1 13 0M9 15a4.5 4.5 0 0 1 6 0M12 18.5v.2"/>,
  wired: <path d="M3 4h18v13h-5v3H8v-3H3zM7.5 4v5m3-5v5m3-5v5m3-5v5"/>,
  chevron: <path d="m9 6 6 6-6 6"/>,
  search: <><circle cx="10.5" cy="10.5" r="7"/><path d="m16 16 5 5"/></>,
  block: <><circle cx="12" cy="12" r="9"/><path d="M5.6 5.6 18.4 18.4"/></>,
  settings: <><path d="M3 7h4m5 0h9M3 17h9m5 0h4"/><circle cx="9.5" cy="7" r="2.5"/><circle cx="14.5" cy="17" r="2.5"/></>,
  hosts: <><rect x="3" y="3" width="18" height="7" rx="2"/><rect x="3" y="14" width="18" height="7" rx="2"/>
    <path d="M7 6.5h.01M7 17.5h.01M14 6.5h3m-3 11h3"/></>,
  power: <path d="M12 3v9M6.5 5.5a9 9 0 1 0 11 0"/>,
  plus: <path d="M5 12h14M12 5v14"/>,
  activity: <path d="M2 12h5l3-9 4 18 3-9h5"/>,
  thermometer: <path d="M14 14.76V5a2 2 0 0 0-4 0v9.76a4 4 0 1 0 4 0ZM12 9v9"/>,
  sum: <path d="M19 7V4H5l7 8-7 8h14v-3"/>,
  menu: <path d="M3 5h18M3 12h18M3 19h18"/>,
  check: <path d="m4 12 5 5L20 6"/>,
  close: <path d="m5 5 14 14M19 5 5 19"/>,
  panelClose: <><rect x="3" y="4" width="18" height="16" rx="3"/><path d="M9 4v16m7-11-3 3 3 3"/></>,
  panelOpen: <><rect x="3" y="4" width="18" height="16" rx="3"/><path d="M9 4v16m5-11 3 3-3 3"/></>,
  calendar: <><rect x="3" y="5" width="18" height="16" rx="3"/><path d="M7 3v4m10-4v4M3 10h18m-9 3v2.5l2 1"/></>,
  clock: <><circle cx="12" cy="12" r="9"/><path d="M12 7v5l3 2"/></>,
  user: <><circle cx="12" cy="7" r="4"/><path d="M4 21v-2a6 6 0 0 1 6-6h4a6 6 0 0 1 6 6v2"/></>,
  router: <><rect x="2" y="12" width="20" height="8" rx="2.5"/><path d="M6 12V4m12 8V4M6 16h.01M10 16h.01m5 0h3"/></>,
  cpu: <><rect x="5" y="5" width="14" height="14" rx="2.5"/><rect x="9" y="9" width="6" height="6" rx="1"/>
    <path d="M9 2v3m6-3v3M9 19v3m6-3v3M2 9h3m-3 6h3m14-6h3m-3 6h3"/></>,
  memory: <><rect x="2" y="5" width="20" height="12" rx="2"/>
    <path d="M6 9v4m4-4v4m4-4v4m4-4v4M6 17v2m4-2v2m4-2v2m4-2v2"/></>,
  globe: <><circle cx="12" cy="12" r="9"/><ellipse cx="12" cy="12" rx="4" ry="9"/><path d="M3 12h18"/></>,
  lan: <><rect x="9" y="3" width="6" height="5" rx="1"/><rect x="2" y="16" width="7" height="5" rx="1"/>
    <rect x="15" y="16" width="7" height="5" rx="1"/><path d="M12 8v4m-6.5 4v-4h13v4"/></>,
  lock: <><rect x="4.5" y="10" width="15" height="11" rx="3"/><path d="M7.5 10V7a4.5 4.5 0 0 1 9 0v3M12 14.5v2"/></>,
  eye: <><path d="M2 12q10-15.5 20 0-10 15.5-20 0Z"/><circle cx="12" cy="12" r="3.2"/></>,
  eyeOff: <path d="m3 3 18 18m-4.2-4.2C11 20.7 5 17.9 2 12a17 17 0 0 1 4.8-5.2m3.4-2.2C14.7 3.5 19.3 6.6 22 12a15 15 0 0 1-2.6 3.3M10 10a3 3 0 0 0 4 4"/>,
  arrow: <path d="M4 12h16m-7-7 7 7-7 7"/>,
  logout: <path d="M10 3H5a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h5M9 12h12m-5-5 5 5-5 5"/>,
  refresh: <path d="M3.5 10A8.7 8.7 0 0 1 19 6.5L21 9m0-6v6h-6m5.5 5A8.7 8.7 0 0 1 5 17.5L3 15m0 6v-6h6"/>,
};

export function Icon({ name }: { name: keyof typeof icons }) {
  return <svg aria-hidden="true" className={name} width="20" height="20" viewBox="0 0 24 24"
    fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round">
    {icons[name]}
  </svg>;
}
