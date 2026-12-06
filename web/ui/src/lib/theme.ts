// The theme is a per-user preference kept in this browser.
export type Theme = "system" | "light" | "dark";

const key = (user: string) => `netrove.theme.${user}`;

export function loadTheme(user: string): Theme {
  const v = localStorage.getItem(key(user));
  return v === "light" || v === "dark" ? v : "system";
}

export function saveTheme(user: string, t: Theme) {
  localStorage.setItem(key(user), t);
  applyTheme(t);
}

export function applyTheme(t: Theme) {
  if (t === "system") delete document.documentElement.dataset.theme;
  else document.documentElement.dataset.theme = t;
}
