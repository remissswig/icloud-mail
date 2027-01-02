import { apiRequest } from "./client.js";

export function listTaskCenter({ status = "", source = "", q = "", limit = 30, offset = 0 } = {}, options = {}) {
  const query = new URLSearchParams({ status, source, q, limit: String(limit), offset: String(offset) });
  return apiRequest(`/task-center?${query}`, { ...options, bypassCache: true });
}
export function getTaskCenter(id, options = {}) {
  return apiRequest(`/task-center/${encodeURIComponent(id)}`, { ...options, bypassCache: true });
}
export function createOnboardTask(payload, csrfToken) {
  return apiRequest("/task-center/onboard", { method: "POST", body: payload, csrfToken });
}
export function saveTaskCenterSettings(payload, csrfToken) {
  return apiRequest("/task-center/settings", { method: "PUT", body: payload, csrfToken });
}
export function importOnboardTasks(payload, csrfToken) {
  return apiRequest("/task-center/onboard/import", { method: "POST", body: payload, csrfToken });
}
export function retryTaskCenter(id, csrfToken) {
  return apiRequest(`/task-center/${encodeURIComponent(id)}/retry`, { method: "POST", body: {}, csrfToken });
}
export function verifyOnboardTask(id, payload, csrfToken) {
  return apiRequest(`/task-center/${encodeURIComponent(id)}/verify`, { method: "POST", body: payload, csrfToken });
}
