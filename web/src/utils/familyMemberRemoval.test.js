import test from "node:test";
import assert from "node:assert/strict";
import { buildFamilyRemovalPlan, executeFamilyRemovalPlan } from "./familyMemberRemoval.js";

test("remove-all protects organizer and self, skips children and ambiguous identities, deduplicates members", () => {
  const entries = buildFamilyRemovalPlan([
    { isOrganizer: true, memberKey: "organizer" },
    { isSelf: true, memberKey: "self" },
    { localAccountId: 6, memberKey: "organizer-missing-flag" },
    { appleId: "MAIN@EXAMPLE.COM", memberKey: "organizer-email" },
    { localEmail: "main@example.com", memberKey: "organizer-local-email" },
    { localAccountId: 7, memberKey: "adult", appleId: "masked***@example.com" },
    { localAccountId: 7, memberKey: "duplicate-adult" },
    { isChild: true, memberKey: "child" },
    { appleId: "masked***@example.net" },
    { appleId: "external@example.com" },
    { localAccountId: 9, appleId: "masked***@example.org" },
    { memberKey: "external-a", appleId: "m***@example.net" },
    { memberKey: "external-b", appleId: "m***@example.net" },
  ], { id: 6, email: "main@example.com" });
  assert.equal(entries.length, 7);
  assert.deepEqual(entries[0].payload, { member_key: "adult", target_account_id: 7 });
  assert.equal(entries[1].skipReason, "child");
  assert.equal(entries[2].skipReason, "missing_identity");
  assert.deepEqual(entries[3].payload, { member_apple_id: "external@example.com" });
  assert.deepEqual(entries[4].payload, { target_account_id: 9 });
  assert.deepEqual(entries[5].payload, { member_key: "external-a" });
  assert.deepEqual(entries[6].payload, { member_key: "external-b" });
});

test("remove-all sends sequential mutations, continues after failure, and never resends success or skipped members", async () => {
  const entries = buildFamilyRemovalPlan([
    { memberKey: "a" }, { memberKey: "b" }, { memberKey: "c" }, { isChild: true, memberKey: "child" },
  ]);
  const calls = [], results = [];
  let active = 0, maximum = 0;
  const failure = new Error("Apple refused member b");
  const remove = async (payload) => {
    active += 1; maximum = Math.max(maximum, active); calls.push(payload.member_key);
    await new Promise((resolve) => setTimeout(resolve, 5));
    active -= 1;
    if (payload.member_key === "b") throw failure;
    return payload.member_key;
  };
  await executeFamilyRemovalPlan(entries, remove, { onRemoved: (value) => results.push(value) });
  assert.equal(maximum, 1);
  assert.deepEqual(calls, ["a", "b", "c"]);
  assert.deepEqual(results, ["a", "c"]);
  assert.deepEqual(entries.map((entry) => entry.status), ["done", "failed", "done", "skipped"]);
  assert.equal(entries[1].error, failure);
  await executeFamilyRemovalPlan(entries, remove);
  assert.equal(calls.length, 3);
});

test("a stale dialog stops before removing another member; later roster additions stay outside the confirmed plan", async () => {
  const members = [{ memberKey: "a" }, { memberKey: "b" }];
  const entries = buildFamilyRemovalPlan(members);
  members.push({ memberKey: "new-member" });
  let current = true;
  const calls = [];
  await executeFamilyRemovalPlan(entries, async (payload) => { calls.push(payload.member_key); current = false; }, { isCurrent: () => current });
  assert.deepEqual(calls, ["a"]);
  assert.deepEqual(entries.map((entry) => entry.status), ["done", "pending"]);
});
