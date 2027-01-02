function normalizedEmail(value) {
  return String(value || "").trim().toLowerCase();
}

// Freeze the confirmed roster. Never expand a running operation to new members.
export function buildFamilyRemovalPlan(members, organizer = {}) {
  const organizerId = Number(organizer.id || 0);
  const organizerEmails = new Set([organizer.email, organizer.appleLoginId].map(normalizedEmail).filter(Boolean));
  const seen = new Set();
  const entries = [];
  for (const member of members || []) {
    if (!member || member.isOrganizer || member.isSelf) continue;
    const localId = Number(member.localAccountId || 0);
    const emails = [member.appleId, member.localEmail].map(normalizedEmail).filter(Boolean);
    if ((organizerId > 0 && localId === organizerId) || emails.some((email) => organizerEmails.has(email))) continue;
    const memberKey = String(member.memberKey || "").trim();
    const appleId = String(member.appleId || "").trim();
    // Masked Apple IDs can collide across distinct external family members.
    const identifiers = [memberKey && `key:${memberKey}`, localId > 0 && `id:${localId}`, ...emails.filter((email) => email.includes("@") && !email.includes("*")).map((email) => `email:${email}`)].filter(Boolean);
    if (identifiers.some((id) => seen.has(id))) continue;
    identifiers.forEach((id) => seen.add(id));
    const payload = {};
    if (memberKey) payload.member_key = memberKey;
    else if (appleId.includes("@") && !appleId.includes("*")) payload.member_apple_id = appleId;
    if (Number.isSafeInteger(localId) && localId > 0) payload.target_account_id = localId;
    const skipReason = member.isChild ? "child" : Object.keys(payload).length === 0 ? "missing_identity" : "";
    entries.push({
      key: identifiers[0] || `unknown:${entries.length}`,
      label: member.localEmail || member.appleId || member.displayName || `#${localId || "?"}`,
      payload,
      status: skipReason ? "skipped" : "pending",
      skipReason,
      error: null,
    });
  }
  return entries;
}

// Each existing remove API verifies Apple's roster before returning success.
// Serial writes avoid overlapping mutations of the same family group.
export async function executeFamilyRemovalPlan(entries, remove, { isCurrent = () => true, onRemoved = () => {} } = {}) {
  for (const entry of entries) {
    if (!isCurrent()) break;
    if (entry.status !== "pending") continue;
    entry.status = "running";
    try {
      const result = await remove({ ...entry.payload });
      entry.status = "done";
      onRemoved(result);
    } catch (error) {
      entry.status = "failed";
      entry.error = error;
    }
  }
}
