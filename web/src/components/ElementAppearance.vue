<script setup>
import { computed, onBeforeUnmount, onMounted, ref } from 'vue';
import { Monitor, Moon, Sunny } from '@element-plus/icons-vue';
import { useTheme } from '../stores/theme.js';
import { useI18n } from '../i18n/index.js';
import { DENSITY_CHANGE_EVENT, getDensityPreference, setDensityPreference } from '../utils/densityPreference.js';

const { preference, setTheme } = useTheme();
const { tt } = useI18n();
const visible = ref(false);
const density = ref(getDensityPreference());
const icon = computed(() => preference.value === 'dark' ? Moon : preference.value === 'light' ? Sunny : Monitor);
const options = computed(() => [
  { value: 'light', label: tt('浅色', 'Light') },
  { value: 'dark', label: tt('深色', 'Dark') },
  { value: 'system', label: tt('跟随系统', 'System') },
]);
function syncDensity() { density.value = getDensityPreference(); }
function changeDensity(value) { setDensityPreference(value); syncDensity(); }
onMounted(() => window.addEventListener(DENSITY_CHANGE_EVENT, syncDensity));
onBeforeUnmount(() => window.removeEventListener(DENSITY_CHANGE_EVENT, syncDensity));
</script>

<template>
  <el-popover v-model:visible="visible" trigger="click" placement="bottom-end" :width="310" popper-class="element-appearance-popover">
    <template #reference>
      <el-button :icon="icon" :aria-label="tt('外观设置', 'Appearance')" :title="tt('外观设置', 'Appearance')" circle />
    </template>
    <div class="element-appearance">
      <h3>{{ tt('外观设置', 'Appearance') }}</h3>
      <label>{{ tt('主题模式', 'Theme') }}</label>
      <el-radio-group :model-value="preference" @update:model-value="setTheme">
        <el-radio-button v-for="option in options" :key="option.value" :value="option.value">{{ option.label }}</el-radio-button>
      </el-radio-group>
      <label>{{ tt('界面缩放', 'Interface scale') }}</label>
      <el-select :model-value="density" :aria-label="tt('界面缩放', 'Interface scale')" @update:model-value="changeDensity">
        <el-option :label="tt('自动（标准）', 'Auto (standard)')" value="auto" />
        <el-option v-for="value in ['85', '100']" :key="value" :label="`${value}%`" :value="value" />
      </el-select>
    </div>
  </el-popover>
</template>
