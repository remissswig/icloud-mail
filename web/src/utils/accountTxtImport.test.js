import assert from "node:assert/strict";
import test from "node:test";
import { decodeAccountTxt, previewAccountTxt, MAX_ACCOUNT_TXT_BYTES } from "./accountTxtImport.js";

test("TXT preview supports BOM, CRLF, both URL schemes and safe display rows", () => {
  const rows = previewAccountTxt("\uFEFFa@example.com----secret-password----http://codes.example.com/get?private-token\r\n\r\nb@example.com----pw----https://codes.example.com/get");
  assert.deepEqual(rows.map(row => [row.line, row.email, row.error]), [[1, "a@example.com", ""], [3, "b@example.com", ""]]);
  assert.doesNotMatch(JSON.stringify(rows), /secret-password|private-token|codeURL|password/);
});
test("TXT preview blocks duplicate accounts and reports bad lines without raw secrets", () => {
  const rows = previewAccountTxt("a@example.com----pw----https://codes.example.com\nA@example.com----pw----http://codes.example.com\nbad----secret-password----private-token");
  assert.match(rows[1].error, /第 1 行/); assert.ok(rows[2].error); assert.equal(rows[2].email, "");
  assert.doesNotMatch(JSON.stringify(rows), /secret-password|private-token/);
  assert.throws(() => previewAccountTxt(" \r\n"));
  assert.throws(() => previewAccountTxt(Array.from({ length: 201 }, (_, i) => `a${i}@example.com----pw----https://codes.example.com`).join("\n")), /200/);
});
test("TXT decoder handles UTF-8 BOM, UTF-16 BOM, GB18030 and size limits", () => {
  assert.equal(decodeAccountTxt(new TextEncoder().encode("\uFEFFa@example.com")), "a@example.com");
  assert.equal(decodeAccountTxt(Uint8Array.from([0xff, 0xfe, 0x61, 0x00])), "a");
  assert.equal(decodeAccountTxt(Uint8Array.from([0xfe, 0xff, 0x00, 0x61])), "a");
  assert.equal(decodeAccountTxt(Uint8Array.from([0xd6, 0xd0, 0xce, 0xc4])), "中文");
  assert.throws(() => decodeAccountTxt(new Uint8Array(MAX_ACCOUNT_TXT_BYTES + 1)), /128 KB/);
});
