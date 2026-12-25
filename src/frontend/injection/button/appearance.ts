export const actionLabels = {
  disabled: "优化",
  optimize: "优化",
  cancel: "取消",
  restore: "还原",
} as const;

export const actionHints = {
  disabled: "请输入文本",
  optimize: "优化提示词",
  cancel: "取消优化",
  restore: "还原原文",
} as const;

// Paths and gradient stops from the approved 星羽 prototype.
const iconPaths = {
  disabled: "M7 2Q7 8 1 9Q7 10 7 16Q8 10 13 9Q8 8 7 2ZM14 1V5M12 3H16",
  cancel: "M14 8A6 6 0 1 1 8 2",
  restore: "M2 7L6 3M2 7L6 11M2 7H10A4 4 0 0 1 10 15H7",
} as const;

export function actionIcon(state: keyof typeof actionLabels): string {
  if (state !== "optimize") {
    return `<svg aria-hidden="true" viewBox="0 0 18 18" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round">
      <path d="${iconPaths[state]}"/>
    </svg>`;
  }

  return `<svg aria-hidden="true" class="feather" viewBox="0 0 20 20">
    <defs><linearGradient id="feather" x1="0" y1="0" x2=".9" y2="1">
      <stop offset=".12" stop-color="#63fff2"/><stop offset=".40" stop-color="#78baff"/>
      <stop offset=".64" stop-color="#b593ff"/><stop offset=".90" stop-color="#ff91db"/>
    </linearGradient></defs>
    <g class="plume"><path fill="url(#feather)" d="M2 19L4 14C3 8 8 2 18.8 1L17 6L13 8L16 8C14 12 11 14.8 6.2 15L14 6L3 19Z"/></g>
    <g transform="translate(16 15.5)"><path class="glint" fill="#f3a4ff" d="M0 -3.6Q.65 -.7 3.5 0Q.65 .7 0 3.6Q-.65 .7 -3.5 0Q-.65 -.7 0 -3.6Z"/></g>
  </svg>`;
}

export function mouseIcon(right: boolean): string {
  const highlight = right
    ? 'transform="translate(16 0) scale(-1 1)" fill="#e0aaff"'
    : 'fill="#83e7ff"';
  return `<svg viewBox="0 0 16 20" aria-hidden="true">
    <rect x="1.5" y="1" width="13" height="18" rx="6.5" fill="none" stroke="#bfc0ca" stroke-width="1.3"/>
    <path d="M8 1v7M2 8h12" stroke="#bfc0ca"/>
    <path d="M2.6 7Q2.9 2.8 7 2.15V7Z" ${highlight}/>
  </svg>`;
}

export const manageItem = `<svg aria-hidden="true" viewBox="0 0 20 20" fill="none" stroke-width="1.55" stroke-linecap="round" stroke-linejoin="round">
  <defs><linearGradient id="aurora" x2="1" y2="1"><stop stop-color="#70fff4"/><stop offset=".52" stop-color="#93b5ff"/><stop offset="1" stop-color="#f895eb"/></linearGradient></defs>
  <g stroke="url(#aurora)"><rect x="5.5" y="2" width="12.5" height="12.5" rx="3"/><path d="M2 6v9a3 3 0 003 3h9"/></g>
  <path d="M9 6.5h5.5M9 10h3.5" stroke="#cee1ff"/>
</svg>
元提示词管理
<svg class="arrow" aria-hidden="true" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="M3.5 12.5l9-9m-7 0h7v7"/></svg>`;
