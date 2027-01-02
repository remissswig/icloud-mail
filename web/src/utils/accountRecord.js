// Split only the first two delimiters: a provider URL may itself contain ----.
export function parseAccountRecord(raw) {
  const text = String(raw ?? "").trim();
  if (/[\r\n]/.test(text)) throw new Error("请每次输入一行账号");
  const first = text.indexOf("----");
  const second = text.indexOf("----", first + 4);
  if (first < 1 || second < 0) throw new Error("输入格式：账户----密码----url接码地址");
  const appleLoginId = text.slice(0, first).trim();
  const password = text.slice(first + 4, second);
  const codeURL = text.slice(second + 4).trim().replace(/^https\\:\/\//i, "https://");
  if (!/^[^\s@<>]+@[^\s@<>]+\.[^\s@<>]+$/.test(appleLoginId) || !password || password.length > 1024) throw new Error("账号或密码格式无效");
  let url;
  try { url = new URL(codeURL); } catch { throw new Error("接码地址格式无效"); }
  if (url.protocol !== "https:" || url.username || url.password || url.hash) throw new Error("接码地址须为公网 HTTPS URL");
  return { appleLoginId, password, codeURL };
}
