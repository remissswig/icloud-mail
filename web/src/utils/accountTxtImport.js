import { parseAccountRecord } from "./accountRecord.js";

export const MAX_ACCOUNT_TXT_BYTES = 128 * 1024;
export const MAX_ACCOUNT_TXT_ROWS = 200;

export function decodeAccountTxt(bytes) {
  if (bytes.byteLength > MAX_ACCOUNT_TXT_BYTES) throw new Error("TXT 文件不能超过 128 KB");
  if (bytes[0] === 0xff && bytes[1] === 0xfe) return new TextDecoder("utf-16le", { fatal: true }).decode(bytes);
  if (bytes[0] === 0xfe && bytes[1] === 0xff) return new TextDecoder("utf-16be", { fatal: true }).decode(bytes);
  try { return new TextDecoder("utf-8", { fatal: true }).decode(bytes); }
  catch { return new TextDecoder("gb18030", { fatal: true }).decode(bytes); }
}

// Preview contains only safe display fields; credentials remain solely in the
// transient text that is sent once to the authenticated import endpoint.
export function previewAccountTxt(text) {
  const rows = [], seen = new Map();
  for (const [index, raw] of String(text).replace(/^\uFEFF/, "").split(/\r\n|\n|\r/).entries()) {
    if (!raw.trim()) continue;
    if (rows.length >= MAX_ACCOUNT_TXT_ROWS) throw new Error("每次最多导入 200 个账号，请拆分文件");
    const row = { line: index + 1, email: "", error: "" };
    try {
      const parsed = parseAccountRecord(raw);
      row.email = parsed.appleLoginId.toLowerCase();
      if (seen.has(row.email)) row.error = `账号与第 ${seen.get(row.email)} 行重复`;
      else seen.set(row.email, row.line);
    } catch { row.error = "格式无效；请使用 账户----密码----HTTP 或 HTTPS 设备码地址"; }
    rows.push(row);
  }
  if (!rows.length) throw new Error("TXT 文件中没有账号记录");
  return rows;
}
