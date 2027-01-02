<template>
  <section class="page-stack unified-tasks" aria-labelledby="unified-tasks-title">
    <SectionHeader id="unified-tasks-title" title="任务中心" description="账号接入、批量操作、自动调度和业务执行记录，统一查看进度与日志。">
      <template #actions>
        <el-switch v-model="autoRefresh" active-text="自动刷新" />
        <el-button :loading="loading" @click="refresh">刷新</el-button>
        <el-button @click="router.push({ name: 'tasks' })">批量任务管理</el-button>
        <el-dropdown @command="role => router.push({ name: 'account-new', query: { role } })">
          <el-button type="primary">添加账号 ▾</el-button>
          <template #dropdown><el-dropdown-menu><el-dropdown-item command="primary">添加 iCloud 主号</el-dropdown-item><el-dropdown-item command="member">添加 iCloud 子号</el-dropdown-item></el-dropdown-menu></template>
        </el-dropdown>
      </template>
    </SectionHeader>
    <RequestAlert v-if="error" :error="error" closable @close="error = null" />
    <div class="task-execution-settings">
      <span>账号接入 / 批量处理并发</span>
      <el-input-number v-model="concurrencyDraft" :min="1" :max="20" :precision="0" :step="1" controls-position="right" :disabled="!canConfigure || savingConcurrency" aria-label="任务并发数" />
      <el-button v-if="canConfigure" :loading="savingConcurrency" :disabled="concurrencyDraft === execution.concurrency" @click="saveConcurrency">保存并发</el-button>
      <el-tag>当前执行 {{ execution.active || 0 }} / {{ execution.concurrency || 5 }}</el-tag>
      <small class="field-help">默认 5；降低后等待正在执行的任务完成，等待人工验证不占并发名额。设备保活与 Webhook 使用各自调度规则。</small>
    </div>
    <div class="task-metrics">
      <button v-for="metric in metrics" :key="metric.key" class="task-metric" :class="{ selected: status === metric.key }" @click="status = metric.key; applyFilters()">
        <span>{{ metric.label }}</span><strong>{{ counts[metric.key || 'all'] || 0 }}</strong>
      </button>
    </div>
    <div class="task-toolbar">
      <el-input v-model="query" clearable placeholder="搜索任务、账号或任务编号" @keyup.enter="applyFilters" @clear="applyFilters" />
      <el-select v-model="source" placeholder="全部来源" @change="applyFilters">
        <el-option label="全部来源" value="" /><el-option label="账号接入 / 操作记录" value="operation" /><el-option label="批量任务" value="batch" /><el-option label="设备与保活调度" value="runtime" /><el-option label="隐私邮箱创建" value="creation" /><el-option label="隐私邮箱删除" value="deletion" /><el-option label="邮箱池回收" value="retirement" /><el-option label="定时创建" value="schedule" /><el-option label="网页保活" value="autologin" /><el-option label="Webhook 投递" value="webhook" />
      </el-select>
      <el-button @click="applyFilters">搜索</el-button>
      <span class="field-help">最近更新 {{ formatTime(checkedAt) }}</span>
    </div>
    <el-table :data="items" v-loading="loading" stripe row-key="id" empty-text="暂无符合条件的任务" @row-dblclick="openTask">
      <el-table-column label="任务 / 账号" min-width="250">
        <template #default="{ row }"><el-button link type="primary" @click="openTask(row)">{{ row.title }}</el-button><div class="field-help">{{ row.target || (row.account_id ? `账号 #${row.account_id}` : sourceLabel(row.source)) }}</div><small class="task-id">{{ row.id }}</small></template>
      </el-table-column>
      <el-table-column label="状态" width="115"><template #default="{ row }"><el-tag :type="statusType(row.status)">{{ statusLabel(row.status) }}</el-tag></template></el-table-column>
      <el-table-column label="进度 / 执行阶段" min-width="240"><template #default="{ row }">
        <el-progress v-if="row.progress || row.total || row.status === 'succeeded'" :percentage="Math.min(100, row.progress || 0)" :status="row.status === 'failed' ? 'exception' : row.status === 'succeeded' ? 'success' : undefined" />
        <span v-else>{{ row.status === 'running' ? '执行中，等待阶段结果' : row.status === 'queued' ? '排队 / 定时等待' : statusLabel(row.status) }}</span>
        <div class="field-help">{{ row.stage }} <span v-if="row.total">{{ row.completed }} / {{ row.total }} 项</span></div>
        <div v-if="row.error_message" class="task-error">{{ row.error_message }}</div>
      </template></el-table-column>
      <el-table-column label="最近更新" width="175"><template #default="{ row }">{{ formatTime(row.updated_at) }}</template></el-table-column>
      <el-table-column label="操作" width="195" fixed="right"><template #default="{ row }">
        <el-button link type="primary" @click="openTask(row)">日志 / 明细</el-button>
        <el-button v-if="row.can_retry" link type="danger" :loading="acting === row.id" @click="retry(row)">重跑失败</el-button>
        <el-button v-if="row.can_verify" link type="warning" @click="openTask(row)">继续验证</el-button>
      </template></el-table-column>
    </el-table>
    <el-pagination background layout="total, prev, pager, next, sizes" :total="total" :page-size="pageSize" :page-sizes="[15,30,50,100]" v-model:current-page="page" @current-change="refresh" @size-change="size => { pageSize = size; page = 1; refresh(); }" />
    <p class="field-help">账号接入在后台持续执行。重跑仅针对允许重试的失败项；支付、删除等不可逆操作需回原功能页确认。各来源最多展示最近 2,000 条记录。</p>

    <el-drawer v-model="drawer" title="任务执行详情" size="min(900px, 96vw)" destroy-on-close @closed="closeTask">
      <RequestAlert v-if="detailError" :error="detailError" closable @close="detailError = null" />
      <template v-if="detail?.task">
        <div class="task-detail-heading"><h2>{{ detail.task.title }}</h2><el-tag :type="statusType(detail.task.status)">{{ statusLabel(detail.task.status) }}</el-tag></div>
        <el-descriptions :column="2" border>
          <el-descriptions-item label="任务编号" :span="2">{{ detail.task.id }}</el-descriptions-item>
          <el-descriptions-item label="账号">{{ detail.task.target || `#${detail.task.account_id || '—'}` }}</el-descriptions-item>
          <el-descriptions-item label="执行次数">{{ detail.task.attempts || '—' }}</el-descriptions-item>
          <el-descriptions-item label="创建">{{ formatTime(detail.task.created_at) }}</el-descriptions-item>
          <el-descriptions-item label="开始">{{ formatTime(detail.task.started_at) }}</el-descriptions-item>
          <el-descriptions-item label="完成">{{ formatTime(detail.task.finished_at) }}</el-descriptions-item>
          <el-descriptions-item label="请求编号">{{ detail.task.request_id || '—' }}</el-descriptions-item>
        </el-descriptions>
        <el-progress class="task-detail-progress" :percentage="detail.task.progress || 0" :status="detail.task.status === 'succeeded' ? 'success' : detail.task.status === 'failed' ? 'exception' : undefined" />
        <el-alert v-if="detail.task.error_message" type="error" :title="detail.task.error_message" :description="detail.task.error_code" :closable="false" show-icon />
        <el-alert v-if="detail.result?.mailbox_bootstrap_warning" type="warning" :title="detail.result.mailbox_bootstrap_warning" :closable="false" />
        <el-form v-if="detail.task.can_verify" class="task-verify" label-position="top" @submit.prevent="verify">
          <el-alert type="warning" title="等待 Apple 双重验证" description="自动接码未完成或未配置接码地址。输入验证码继续已有接入，不会重新创建设备；验证码过期可在待办验证中重新发送。" :closable="false" />
          <el-form-item label="6 位验证码"><el-input v-model="code" maxlength="6" inputmode="numeric" autocomplete="one-time-code" /></el-form-item>
          <el-form-item label="验证方式"><el-select v-model="verifyMethod" :disabled="detail.result?.code_method === 'trusted_device'"><el-option label="可信设备验证码" value="trusted_device" /><el-option v-if="detail.result?.code_method !== 'trusted_device'" label="短信验证码" value="sms" /></el-select></el-form-item>
          <el-form-item v-if="verifyMethod === 'sms' && detail.result?.trusted_phones?.length" label="已接收验证码的手机号"><el-select v-model="phoneID"><el-option v-for="phone in detail.result.trusted_phones" :key="phone.id" :value="phone.id" :label="phone.label || `Phone #${phone.id}`" /></el-select></el-form-item>
          <el-button type="primary" native-type="submit" :loading="verifying">提交验证码并继续</el-button>
          <el-button @click="router.push({ name: 'approvals' })">待办验证</el-button>
        </el-form>
        <div class="task-detail-actions"><el-button :loading="detailLoading" @click="loadDetail">刷新日志</el-button><el-switch v-model="followLogs" active-text="跟随最新日志" /><el-button v-if="detail.task.can_retry" type="danger" plain :loading="acting === detail.task.id" @click="retry(detail.task)">重跑失败</el-button><el-button v-if="detail.task.detail_path" @click="router.push(detail.task.detail_path)">打开关联功能</el-button></div>
        <el-tabs v-model="detailTab">
          <el-tab-pane label="执行日志" name="logs">
            <div ref="logBox" class="task-logs" role="log" aria-label="任务执行日志">
              <div v-for="event in detail.events || []" :key="event.id || `${event.stage}-${event.created_at}`" class="task-log-line" :class="event.level"><time>{{ formatTime(event.created_at) }}</time><strong>[{{ event.stage }}]</strong><span>{{ event.message }}</span></div>
              <template v-if="detail.runtime_logs?.length"><div class="task-log-separator">关联运行日志（已脱敏，进程内最近记录）</div><div v-for="entry in [...detail.runtime_logs].reverse()" :key="`runtime-${entry.id}`" class="task-log-line"><time>{{ formatTime(entry.created_at) }}</time><strong>[{{ entry.level }}]</strong><span>{{ entry.summary || entry.message }}</span></div></template>
              <el-empty v-if="!detail.events?.length" description="日志尚未产生，任务开始后自动更新" />
            </div>
          </el-tab-pane>
          <el-tab-pane label="执行明细" name="items">
            <el-table v-if="detail.items?.length" :data="detail.items" stripe>
              <el-table-column prop="seq" label="#" width="55" /><el-table-column prop="target_label" label="目标" /><el-table-column prop="status" label="状态" /><el-table-column prop="attempts" label="次数" width="65" /><el-table-column prop="result_summary" label="结果" /><el-table-column prop="error_message" label="失败原因" />
            </el-table>
            <el-timeline v-else-if="detail.result?.steps?.length"><el-timeline-item v-for="step in detail.result.steps" :key="step.id" :type="step.status === 'completed' ? 'success' : 'primary'">{{ step.id }} · {{ step.status }} {{ step.message }}</el-timeline-item></el-timeline>
            <el-empty v-else description="单任务的执行阶段和错误详情见日志；批量任务在此展示每一项结果" />
          </el-tab-pane>
        </el-tabs>
      </template>
      <el-skeleton v-else :rows="6" animated />
    </el-drawer>
  </section>
</template>

<script setup>
import { computed, ref, onMounted, onBeforeUnmount, nextTick } from "vue";
import { useRouter, useRoute } from "vue-router";
import { ElMessage } from "element-plus";
import SectionHeader from "../components/SectionHeader.vue";
import RequestAlert from "../components/RequestAlert.vue";
import { useAuth } from "../stores/auth.js";
import { listTaskCenter, getTaskCenter, retryTaskCenter, verifyOnboardTask, saveTaskCenterSettings } from "../api/taskCenter.js";

const router = useRouter(), route = useRoute(), auth = useAuth();
const execution = ref({ concurrency: 5, active: 0 }), concurrencyDraft = ref(5), savingConcurrency = ref(false);
const canConfigure = computed(() => auth.canGlobal("manage_account") && auth.canGlobal("approve_signin"));
const items = ref([]), counts = ref({}), loading = ref(false), error = ref(null), checkedAt = ref(null);
const source = ref(""), status = ref(""), query = ref(""), page = ref(1), pageSize = ref(30), total = ref(0), autoRefresh = ref(true);
const drawer = ref(false), detail = ref(null), detailError = ref(null), detailLoading = ref(false), detailTab = ref("logs"), followLogs = ref(true), logBox = ref(null), acting = ref(""), code = ref(""), verifying = ref(false);
const verifyMethod = ref("trusted_device"), phoneID = ref(0);
const metrics = [{ key: "", label: "全部任务" }, { key: "running", label: "执行中" }, { key: "queued", label: "排队 / 定时" }, { key: "waiting", label: "待处理 / 验证" }, { key: "failed", label: "失败" }, { key: "succeeded", label: "已完成" }];
let timer, disposed = false, selectedID = "", controller;
const formatTime = value => value ? new Date(value).toLocaleString("zh-CN", { hour12: false }) : "—";
const statusLabel = value => ({ running: "执行中", queued: "排队 / 定时", waiting: "待处理", failed: "失败", succeeded: "已完成", cancelled: "已取消", submitted: "已受理" })[value] || value;
const statusType = value => ({ running: "primary", queued: "info", waiting: "warning", failed: "danger", succeeded: "success", cancelled: "info" })[value] || "info";
const sourceLabel = value => ({ operation: "操作记录", batch: "批量任务", runtime: "设备调度", creation: "隐私邮箱创建", deletion: "隐私邮箱删除", retirement: "邮箱池回收" })[value] || value;
async function refresh() {
  if (loading.value || disposed) return;
  loading.value = true;
  try {
    const data = await listTaskCenter({ status: status.value, source: source.value, q: query.value, offset: (page.value - 1) * pageSize.value, limit: pageSize.value }, { signal: controller?.signal });
    if (disposed) return;
    const unchanged = concurrencyDraft.value === execution.value.concurrency;
    execution.value = data.execution || { concurrency: 5, active: 0 };
    if (unchanged && !savingConcurrency.value) concurrencyDraft.value = execution.value.concurrency;
    items.value = data.items || []; counts.value = data.counts || {}; checkedAt.value = data.checked_at; total.value = data.pagination?.total || 0; error.value = null;
  } catch (e) { if (!disposed && e.name !== "AbortError") error.value = e; }
  finally { if (!disposed) loading.value = false; }
}
function applyFilters() { page.value = 1; void refresh(); }
async function saveConcurrency() {
  if (savingConcurrency.value || !Number.isInteger(concurrencyDraft.value)) return;
  savingConcurrency.value = true;
  try { execution.value = await saveTaskCenterSettings({ concurrency: concurrencyDraft.value }, auth.state.csrfToken); concurrencyDraft.value = execution.value.concurrency; ElMessage.success("任务并发已保存并立即生效"); }
  catch (e) { error.value = e; }
  finally { savingConcurrency.value = false; }
}
async function openTask(task) { selectedID = typeof task === "string" ? task : task.id; detail.value = null; detailError.value = null; drawer.value = true; code.value = ""; await loadDetail(); verifyMethod.value = detail.value?.result?.method || "trusted_device"; phoneID.value = detail.value?.result?.selected_phone_id || detail.value?.result?.trusted_phones?.[0]?.id || 0; }
function closeTask() { selectedID = ""; code.value = ""; detail.value = null; }
async function loadDetail() {
  if (!selectedID || disposed || detailLoading.value) return;
  const id = selectedID; detailLoading.value = true;
  try {
    const data = await getTaskCenter(id, { signal: controller?.signal });
    if (disposed || selectedID !== id) return;
    detail.value = data; detailError.value = null;
    if (followLogs.value) { await nextTick(); if (logBox.value) logBox.value.scrollTop = logBox.value.scrollHeight; }
  } catch (e) { if (!disposed && selectedID === id && e.name !== "AbortError") detailError.value = e; }
  finally { if (!disposed) detailLoading.value = false; }
}
async function retry(task) {
  if (acting.value) return; acting.value = task.id;
  try { await retryTaskCenter(task.id, auth.state.csrfToken); ElMessage.success("失败任务已重新排队"); await refresh(); if (selectedID) await loadDetail(); }
  catch (e) { if (drawer.value) detailError.value = e; else error.value = e; }
  finally { acting.value = ""; }
}
async function verify() {
  if (verifying.value || !selectedID) return;
  if (!/^\d{6}$/.test(code.value)) { ElMessage.warning("请输入 6 位验证码"); return; }
  verifying.value = true;
  try { await verifyOnboardTask(selectedID, { code: code.value, method: verifyMethod.value, phone_id: phoneID.value }, auth.state.csrfToken); code.value = ""; await loadDetail(); await refresh(); ElMessage.success("验证结果已保存"); }
  catch (e) { detailError.value = e; }
  finally { code.value = ""; verifying.value = false; }
}
onMounted(async () => {
	if (route.query.q) query.value = String(route.query.q);
  controller = new AbortController(); await refresh();
  if (route.query.task) await openTask(String(route.query.task));
  timer = setInterval(() => { if (!autoRefresh.value || document.hidden) return; void refresh(); if (drawer.value && !verifying.value) void loadDetail(); }, 4000);
});
onBeforeUnmount(() => { disposed = true; clearInterval(timer); controller?.abort(); code.value = ""; });
</script>

<style scoped>
.task-execution-settings { display:flex; align-items:center; gap:12px; flex-wrap:wrap; padding:16px; border:1px solid var(--el-border-color-lighter); border-radius:8px; background:var(--el-bg-color); }.task-execution-settings small { flex-basis:100%; }
.task-metrics { display:grid; grid-template-columns:repeat(6,minmax(0,1fr)); gap:12px; }
.task-metric { border:1px solid var(--el-border-color-lighter); border-radius:8px; background:var(--el-bg-color); padding:16px; text-align:left; color:var(--el-text-color-regular); cursor:pointer; }
.task-metric.selected { border-color:var(--el-color-primary); background:var(--el-color-primary-light-9); }
.task-metric strong { display:block; font-size:28px; color:var(--el-text-color-primary); margin-top:8px; }
.task-toolbar,.task-detail-actions { display:flex; gap:12px; align-items:center; flex-wrap:wrap; }
.task-toolbar>.el-input { width:300px; }.task-toolbar>.el-select { width:210px; }
.task-id { color:var(--el-text-color-placeholder); font-size:11px; }.task-error { color:var(--el-color-danger); font-size:12px; }
.task-detail-heading { display:flex; gap:16px; align-items:center; }.task-detail-heading h2 { font-size:20px; }
.task-detail-progress,.task-detail-actions,.task-verify { margin:20px 0; }.task-verify>.el-alert { margin-bottom:16px; }
.task-logs { max-height:460px; overflow:auto; background:var(--el-fill-color-light); border:1px solid var(--el-border-color-lighter); border-radius:6px; padding:14px; font:12px/1.8 ui-monospace,Consolas,monospace; }
.task-log-line { display:flex; gap:10px; overflow-wrap:anywhere; }.task-log-line time { flex:0 0 165px; color:var(--el-text-color-secondary); }.task-log-line.error { color:var(--el-color-danger); }.task-log-line.success { color:var(--el-color-success); }.task-log-line.warning { color:var(--el-color-warning); }
@media(max-width:800px){.task-metrics{grid-template-columns:repeat(3,minmax(0,1fr))}.task-toolbar>.el-input{width:100%}.task-log-line{display:block}.task-metric{padding:10px}.task-detail-heading h2{font-size:17px}}
</style>
