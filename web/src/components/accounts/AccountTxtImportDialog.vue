<template>
  <el-dialog :model-value="modelValue" title="TXT 导入账号（设备码）" width="min(900px, 96vw)" append-to-body destroy-on-close :show-close="!busy" :close-on-click-modal="!busy" :close-on-press-escape="!busy" @update:model-value="value => emit('update:modelValue', value)" @closed="reset">
    <RequestAlert v-if="error" :error="error" closable @close="error = null" />
    <el-alert title="每行一个账号：账户----密码----url接码地址" description="接码地址用于获取设备码，支持 HTTP / HTTPS。提交后在任务中心后台逐个登录，保留发送前旧码过滤规则。" type="info" :closable="false" show-icon />
    <template v-if="!result">
      <el-form label-position="top" class="txt-import-options" :disabled="busy || reading">
        <el-form-item label="导入为"><el-radio-group v-model="accountRole"><el-radio-button value="member">iCloud 子号</el-radio-button><el-radio-button value="primary">iCloud 主号</el-radio-button></el-radio-group></el-form-item>
        <el-form-item label="账号区域"><el-select v-model="region"><el-option label="国际区" value="global" /><el-option label="中国区" value="cn" /></el-select></el-form-item>
        <el-form-item label="自动续签保活"><el-switch v-model="enableAutoLogin" /></el-form-item>
      </el-form>
      <div class="txt-import-file"><input ref="fileInput" type="file" accept=".txt,text/plain" hidden :disabled="busy || reading" aria-label="选择账号 TXT 文件" @change="readFile" /><el-button type="primary" plain :disabled="busy || reading" :loading="reading" @click="fileInput?.click()">选择 TXT 文件</el-button><span>{{ fileName || '尚未选择文件' }}</span><el-button v-if="rows.length" :disabled="busy || reading" @click="clearFile">清除文件</el-button></div>
      <p class="field-help">支持 UTF-8、带 BOM 的 UTF-16 和 GB18030；最多 200 个账号、128 KB。忽略空行；错误行或文件内重复账号需要修正后再提交。密码和接码地址不在预览中显示。</p>
      <el-alert v-if="rows.length" :type="invalidCount ? 'warning' : 'success'" :title="`共 ${rows.length} 行账号，${rows.length - invalidCount} 行格式通过，${invalidCount} 行需修正`" :closable="false" />
      <el-table v-if="rows.length" :data="rows" max-height="360" class="txt-import-preview"><el-table-column prop="line" label="文件行号" width="100" /><el-table-column prop="email" label="账号" min-width="220" /><el-table-column label="检查结果" min-width="240"><template #default="{ row }"><el-tag :type="row.error ? 'danger' : 'success'">{{ row.error || '格式通过 · 设备码' }}</el-tag></template></el-table-column></el-table>
    </template>
    <template v-else>
      <el-result icon="success" title="文件已处理" :sub-title="`已加入 ${result.queued} 个登录任务，跳过 ${result.skipped} 个已有待处理任务的账号。`" />
      <el-alert title="加入队列不代表已登录完成" description="现在可以离开页面，后台会继续执行。实际进度、设备码验证、失败原因与重跑入口在任务中心查看。" type="info" :closable="false" />
      <el-table :data="result.items || []" max-height="320" class="txt-import-preview"><el-table-column prop="line" label="文件行号" width="100" /><el-table-column prop="email" label="账号" min-width="220" /><el-table-column label="结果" min-width="170"><template #default="{ row }">{{ row.status === 'queued' ? '已排队 · 设备码' : '已有待处理任务，已跳过' }}</template></el-table-column></el-table>
    </template>
    <template #footer><el-button :disabled="busy" @click="emit('update:modelValue', false)">{{ result ? '关闭' : '取消' }}</el-button><el-button v-if="!result" type="primary" :loading="busy" :disabled="reading || !rows.length || invalidCount > 0" @click="submit">导入并后台登录（{{ rows.length }}）</el-button><el-button v-else type="primary" @click="openTasks">查看本次任务</el-button></template>
  </el-dialog>
</template>

<script setup>
import { computed, onBeforeUnmount, ref } from "vue";
import { useRouter } from "vue-router";
import { useAuth } from "../../stores/auth.js";
import { importOnboardTasks } from "../../api/taskCenter.js";
import { decodeAccountTxt, previewAccountTxt, MAX_ACCOUNT_TXT_BYTES } from "../../utils/accountTxtImport.js";
import RequestAlert from "../RequestAlert.vue";
defineProps({ modelValue: Boolean });
const emit = defineEmits(["update:modelValue", "completed"]);
const router = useRouter(), auth = useAuth();
const fileInput = ref(null), fileName = ref(""), rows = ref([]), error = ref(null), result = ref(null);
const accountRole = ref("member"), region = ref("global"), enableAutoLogin = ref(true), busy = ref(false), reading = ref(false);
const invalidCount = computed(() => rows.value.filter(row => row.error).length);
let importText = "", readVersion = 0;
function clearFile() { readVersion++; importText = ""; fileName.value = ""; rows.value = []; if (fileInput.value) fileInput.value.value = ""; }
function reset() { clearFile(); error.value = null; result.value = null; accountRole.value = "member"; region.value = "global"; enableAutoLogin.value = true; }
async function readFile(event) {
  const file = event.target.files?.[0]; clearFile(); error.value = null;
  if (!file) return;
  const version = readVersion; reading.value = true;
  try {
    if (!/\.txt$/i.test(file.name)) throw new Error("请选择 .txt 文件");
    if (file.size > MAX_ACCOUNT_TXT_BYTES) throw new Error("TXT 文件不能超过 128 KB");
    const bytes = new Uint8Array(await file.arrayBuffer());
    if (version !== readVersion) return;
    const text = decodeAccountTxt(bytes).replace(/^\uFEFF/, "");
    if (new TextEncoder().encode(text).length > MAX_ACCOUNT_TXT_BYTES) throw new Error("文件解码后不能超过 128 KB");
    rows.value = previewAccountTxt(text); importText = text; fileName.value = file.name;
  } catch (e) { if (version === readVersion) { clearFile(); error.value = e; } }
  finally { reading.value = false; }
}
async function submit() {
  if (busy.value || !rows.value.length || invalidCount.value) return;
  busy.value = true; error.value = null;
  try {
    result.value = await importOnboardTasks({ text: importText, account_role: accountRole.value, region: region.value, enable_auto_login: enableAutoLogin.value }, auth.state.csrfToken);
    clearFile(); emit("completed");
  } catch (e) { error.value = e; }
  finally { busy.value = false; }
}
function openTasks() { const q = result.value?.request_id || ""; emit("update:modelValue", false); router.push({ name: "task-center", query: { q } }); }
onBeforeUnmount(() => { readVersion++; importText = ""; rows.value = []; });
</script>

<style scoped>
.txt-import-options { display:flex; gap:24px; flex-wrap:wrap; margin-top:20px; }.txt-import-options .el-select { width:160px; }
.txt-import-file { display:flex; align-items:center; gap:12px; flex-wrap:wrap; padding:16px; border:1px dashed var(--el-border-color); border-radius:8px; background:var(--el-fill-color-light); }
.txt-import-preview { margin-top:16px; }.field-help { margin:12px 0; color:var(--el-text-color-secondary); line-height:1.6; }
</style>
