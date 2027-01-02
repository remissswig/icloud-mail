import assert from "node:assert/strict";
import test from "node:test";
import { parseAccountRecord } from "./accountRecord.js";

test("account record supports both roles, escaped scheme and delimiters in URL", () => {
  assert.deepEqual(parseAccountRecord(" a@example.com----p a s s----https\\://codes.example.com/get?id=1----2 "), {
    appleLoginId: "a@example.com", password: "p a s s", codeURL: "https://codes.example.com/get?id=1----2",
  });
});
test("account record accepts HTTP and HTTPS code URLs, including escaped schemes", () => {
  for (const scheme of ["http", "https"]) {
    for (const separator of ["://", "\\://"]) {
      assert.equal(parseAccountRecord(`a@example.com----password----${scheme}${separator}codes.example.com/get?id=1`).codeURL, `${scheme}://codes.example.com/get?id=1`);
    }
  }
});
test("account record rejects malformed and unsafe entries without echoing credentials", () => {
  for (const raw of ["a@example.com----secret", "a@example.com--------https://codes.example.com", "a@example.com----secret----javascript:alert(1)", "a@example.com----secret----https://user:pass@codes.example.com", "a@example.com----secret----ftp://codes.example.com", "a@example.com----secret\n----https://codes.example.com"]) {
    assert.throws(() => parseAccountRecord(raw), (error) => !error.message.includes("secret"));
  }
});
