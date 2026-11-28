const TOKEN_KEY = "artex_token";
const DESKTOP_TOKEN_KEY = "artex_desktop_session";

function desktopToken(): string | null {
  if (typeof window === "undefined") return null;
  const fragment = new URLSearchParams(window.location.hash.slice(1));
  const token = fragment.get("desktop_session");
  if (token && /^[a-f0-9]{64}$/.test(token)) {
    sessionStorage.setItem(DESKTOP_TOKEN_KEY, token);
    fragment.delete("desktop_session");
    const remaining = fragment.toString();
    window.history.replaceState(
      null,
      "",
      window.location.pathname + window.location.search + (remaining ? `#${remaining}` : ""),
    );
  }
  return sessionStorage.getItem(DESKTOP_TOKEN_KEY);
}
const COOKIE_MAX_AGE = 7 * 24 * 60 * 60; // 7 天（秒）

export interface CurrentUser {
  id: string;
  name: string;
  username: string;
  email: string;
  avatar: string;
  role: string;
}

export const auth = {
  getToken(): string | null {
    if (typeof window === "undefined") return null;
    // Mock demo：无真实登录，返回一个假 token 让路由守卫放行、直接进主界面。
    return (
      desktopToken() ?? localStorage.getItem(TOKEN_KEY) ?? (process.env.NEXT_PUBLIC_MOCK === "1" ? "mock-demo" : null)
    );
  },

  isDesktop(): boolean {
    return desktopToken() !== null;
  },

  setToken(token: string): void {
    localStorage.setItem(TOKEN_KEY, token);
    // 同步写 cookie，供 Next.js middleware 服务端读取
    document.cookie = `${TOKEN_KEY}=${encodeURIComponent(token)}; path=/; max-age=${COOKIE_MAX_AGE}; SameSite=Lax`;
  },

  clearToken(): void {
    localStorage.removeItem(TOKEN_KEY);
    document.cookie = `${TOKEN_KEY}=; path=/; max-age=0`;
  },

  // 从 JWT payload 的 sub 字段解析当前用户，仅用于展示，不做签名验证。
  getCurrentUser(): CurrentUser | null {
    const token = this.getToken();
    if (!token) return null;
    if (this.isDesktop()) {
      return { id: "local", name: "本机工作台", username: "local", email: "", avatar: "", role: "local" };
    }
    try {
      const parts = token.split(".");
      if (parts.length !== 3) return null;
      // base64url → base64
      const payload = JSON.parse(atob(parts[1].replace(/-/g, "+").replace(/_/g, "/")));
      const username: string = payload.sub ?? "ARTEX";
      return { id: "1", name: username, username, email: "", avatar: "", role: "operator" };
    } catch {
      return null;
    }
  },
};
