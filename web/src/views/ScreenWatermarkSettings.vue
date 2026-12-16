<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { api, ApiError, errorText } from '../lib/api'

type Settings = { text: string; version: number }

const path = '/screen-watermark'
const text = ref('')
const version = ref(0)
const busy = ref(false)
const notice = ref('')
const error = ref('')

/**
 * 用途 读取后台的当前水印文案和配置版本。
 * 参数 无。
 * 返回值 读取配置并更新表单的任务。
 */
async function load() {
  busy.value = true
  version.value = 0
  error.value = ''
  try {
    const settings = await api<Settings>(path)
    text.value = settings.text
    version.value = settings.version
  } catch (failure) {
    error.value = errorText(failure)
  } finally {
    busy.value = false
  }
}

/**
 * 用途 保存第一行文案，成功后更新本页水印并反馈结果。
 * 参数 无，使用表单文案和已读取的版本。
 * 返回值 配置保存任务。版本冲突时要求重新读取。
 */
async function save() {
  if (busy.value || !version.value) return
  notice.value = ''
  error.value = ''
  busy.value = true
  try {
    const settings = await api<Settings>(path, {
      method: 'PUT', body: { text: text.value, expectedVersion: version.value },
    })
    text.value = settings.text
    version.value = settings.version
    window.dispatchEvent(new CustomEvent('grade-business-watermark-changed', { detail: settings.text }))
    notice.value = '已保存。其他已打开的页面刷新后生效。'
  } catch (failure) {
    if (failure instanceof ApiError && failure.status === 409) version.value = 0
    error.value = errorText(failure)
  } finally {
    busy.value = false
  }
}

onMounted(load)
</script>

<template>
  <section class="v2-list" aria-labelledby="screen-watermark-heading">
    <div class="v2-list-header"><h2 id="screen-watermark-heading">屏幕水印</h2></div>
    <form class="form-section" @submit.prevent="save">
      <label class="field">
        <span>第一行文案</span>
        <input v-model="text" type="text" :disabled="busy || !version"
          aria-describedby="screen-watermark-help">
      </label>
      <p id="screen-watermark-help" class="muted">
        最多 40 字，留空恢复「仅供内部使用」。主平台和独立审核页共用，第二行显示当前登录账号。
        屏幕水印为全平台共享配置，修改会影响所有城市。
      </p>
      <p v-if="error" class="form-message error-message" role="alert">{{ error }}</p>
      <p v-if="notice" class="muted" role="status">{{ notice }}</p>
      <div class="form-actions">
        <button v-if="error && !version" type="button" class="button neutral"
          :disabled="busy" @click="load">重新读取配置</button>
        <button type="submit" class="button primary" :disabled="busy || !version">保存</button>
      </div>
    </form>
  </section>
</template>
