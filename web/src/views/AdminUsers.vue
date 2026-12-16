<script setup lang="ts">
import { computed, onMounted, reactive, ref, shallowRef, watch } from 'vue'
import { api, errorText } from '../lib/api'
import V2RouteDialog from '../components/V2RouteDialog.vue'

type RoleCode = 'ROLE_REGULATOR' | 'ROLE_ORG_ADMIN' | 'ROLE_OPERATOR' | 'ROLE_SYS_ADMIN'
type Status = 'active' | 'disabled' | 'expired'
interface UserView {
  id: string; username: string; displayName: string; roleCode: RoleCode
  cityCode?: string; areaCode?: string; subjectId?: string; subjectName?: string
  enabled: boolean; validityMode: 'long_term' | 'fixed_term'; validUntil?: string
  status: Status; mustChangePassword: boolean; createdAt: string; loginPath: string
}
interface Options { areas: { code: string; label: string }[]; subjects: { id: string; name: string; district: string }[] }
interface Receipt { id: string; username: string; roleCode: RoleCode; cityCode?: string; validityMode: string; validUntil?: string; temporaryPassword: string; loginPath: string }

const roleLabels: Record<RoleCode, string> = {
  ROLE_REGULATOR: '监管员',
  ROLE_ORG_ADMIN: '机构管理员',
  ROLE_OPERATOR: '运营者',
  ROLE_SYS_ADMIN: '超级管理员',
}
const statusLabels: Record<Status, string> = { active: '正常', disabled: '已停用', expired: '已过期' }
const cityLabels: Record<string, string> = { '330200': '宁波市', '330800': '衢州市', '331000': '台州市' }
const cityOptions = [{ code: 'ningbo', label: '宁波市' }, { code: 'quzhou', label: '衢州市' }, { code: 'taizhou', label: '台州市' }]

const users = shallowRef<UserView[]>([])
const loading = ref(false)
const failure = ref('')
const notice = ref('')
const createOpen = ref(false)
const saving = ref(false)
const receipt = shallowRef<Receipt>()
const filters = reactive({ q: '', roleCode: '', cityCode: '', status: '' })
const options = ref<Options>({ areas: [], subjects: [] })
const optionsLoading = ref(false)
const editing = shallowRef<UserView>()
const validityEdit = reactive({ mode: 'long_term' as 'long_term' | 'fixed_term', until: '' })
const form = reactive({
  roleCode: 'ROLE_REGULATOR' as RoleCode,
  cityCode: 'ningbo',
  areaCode: '',
  subjectId: '',
  username: '',
  name: '',
  personKey: '',
  validityMode: 'long_term' as 'long_term' | 'fixed_term',
  validUntil: '',
})

const visibleUsers = computed(() => users.value.filter(user => {
  const q = filters.q.trim().toLowerCase()
  if (filters.roleCode && user.roleCode !== filters.roleCode) return false
  if (filters.cityCode && user.cityCode !== filters.cityCode) return false
  if (filters.status && user.status !== filters.status) return false
  return !q || [user.username, user.displayName, user.subjectName ?? ''].some(value => value.toLowerCase().includes(q))
}))

function cityLabel(code?: string) {
  return cityLabels[code ?? ''] ?? '平台'
}
function formatValidity(user: { validityMode: string; validUntil?: string }) {
  if (user.validityMode === 'long_term') return '长期有效'
  if (!user.validUntil) return '-'
  return new Date(user.validUntil).toLocaleString('zh-CN', { timeZone: 'Asia/Shanghai', hour12: false })
}
function toLocalInput(value?: string) {
  if (!value) return ''
  return new Intl.DateTimeFormat('sv-SE', { timeZone: 'Asia/Shanghai', year: 'numeric', month: '2-digit',
    day: '2-digit', hour: '2-digit', minute: '2-digit', hour12: false }).format(new Date(value)).replace(' ', 'T').slice(0, 16)
}
function roleFields(role: RoleCode) { return role === 'ROLE_REGULATOR' || role === 'ROLE_SYS_ADMIN' }
function cityRole(role: RoleCode) { return role !== 'ROLE_SYS_ADMIN' }

async function loadUsers() {
  loading.value = true
  failure.value = ''
  try {
    const result = await api<{ items: UserView[] }>('/admin/users')
    users.value = result.items ?? []
  } catch (error) {
    failure.value = errorText(error)
  } finally {
    loading.value = false
  }
}

async function loadOptions() {
  if (!cityRole(form.roleCode)) {
    options.value = { areas: [], subjects: [] }
    return
  }
  optionsLoading.value = true
  try {
    const result = await api<Options>('/admin/user-options?city=' + encodeURIComponent(form.cityCode) + '&role=' + encodeURIComponent(form.roleCode))
    options.value = { areas: result.areas ?? [], subjects: result.subjects ?? [] }
  } catch (error) {
    failure.value = errorText(error)
    options.value = { areas: [], subjects: [] }
  } finally {
    optionsLoading.value = false
  }
}

function resetForm() {
  form.roleCode = 'ROLE_REGULATOR'
  form.cityCode = 'ningbo'
  form.areaCode = form.subjectId = form.username = form.name = form.personKey = ''
  form.validityMode = 'long_term'
  form.validUntil = ''
  options.value = { areas: [], subjects: [] }
}

function openCreate() {
  receipt.value = undefined
  resetForm()
  createOpen.value = true
  void loadOptions()
}

function closeCreate() { createOpen.value = false }

function toRFC3339(value: string): string {
  if (!value) return ''
  // datetime-local is displayed and interpreted as Beijing time by the administrator.
  return value.length === 16 ? value + ':00+08:00' : value + '+08:00'
}

async function createUser() {
  saving.value = true
  failure.value = ''
  notice.value = ''
  try {
    const body: Record<string, unknown> = {
      username: form.username, name: form.name, roleCode: form.roleCode,
      validityMode: form.validityMode,
    }
    if (cityRole(form.roleCode)) body.cityCode = form.cityCode === 'ningbo' ? '330200' : form.cityCode === 'quzhou' ? '330800' : '331000'
    if (form.roleCode === 'ROLE_REGULATOR') body.areaCode = form.areaCode
    if (form.roleCode === 'ROLE_ORG_ADMIN' || form.roleCode === 'ROLE_OPERATOR') body.subjectId = form.subjectId
    if (roleFields(form.roleCode)) body.personKey = form.personKey
    if (form.validityMode === 'fixed_term') body.validUntil = toRFC3339(form.validUntil)
    const result = await api<Receipt>('/admin/users', { method: 'POST', body })
    receipt.value = result
    createOpen.value = false
    await loadUsers()
  } catch (error) {
    failure.value = errorText(error)
  } finally {
    saving.value = false
  }
}

async function setEnabled(user: UserView, enabled: boolean) {
  if (enabled === false && !window.confirm('停用后该账号立即退出所有会话，确认停用 ' + user.username + '？')) return
  try {
    await api('/admin/users/' + user.id, { method: 'PATCH', body: { enabled } })
    notice.value = enabled ? '账号已启用，请该用户重新登录。' : '账号已停用，现有会话已失效。'
    await loadUsers()
  } catch (error) { failure.value = errorText(error) }
}

function openValidity(user: UserView) {
  editing.value = user
  validityEdit.mode = user.validityMode
  validityEdit.until = toLocalInput(user.validUntil)
}

async function saveValidity() {
  if (!editing.value) return
  if (validityEdit.mode === 'fixed_term' && !validityEdit.until) {
    failure.value = '请选择有效期截止时间。'
    return
  }
  try {
    await api('/admin/users/' + editing.value.id, { method: 'PATCH', body: {
      validityMode: validityEdit.mode,
      validUntil: validityEdit.mode === 'fixed_term' ? toRFC3339(validityEdit.until) : undefined,
    } })
    editing.value = undefined
    notice.value = '有效期已更新，相关账号需要重新登录。'
    await loadUsers()
  } catch (error) { failure.value = errorText(error) }
}

watch(() => [form.roleCode, form.cityCode], () => {
  form.areaCode = ''
  form.subjectId = ''
  if (form.roleCode === 'ROLE_SYS_ADMIN') form.cityCode = ''
  else if (!form.cityCode) form.cityCode = 'ningbo'
  void loadOptions()
})

onMounted(() => { void loadUsers() })
</script>

<template>
  <section class="v2-list form-page admin-users" aria-labelledby="admin-users-title">
    <header class="page-header">
      <div>
        <h2 id="admin-users-title">用户管理</h2>
        <p>超级管理员创建监管员、机构管理员和运营者，并管理账号启停和有效期。其他角色不能访问此页面。</p>
      </div>
      <button type="button" class="button primary" @click="openCreate">创建用户</button>
    </header>
    <p v-if="failure" class="form-message error-message" role="alert">{{ failure }}</p>
    <p v-if="notice" class="form-message" role="status">{{ notice }}</p>

    <section v-if="receipt" class="panel admin-receipt" role="status">
      <h3>用户已创建</h3>
      <p>临时密码仅显示一次，请通过安全渠道交给用户；首次登录必须修改密码。</p>
      <dl>
        <dt>用户名</dt><dd>{{ receipt.username }}</dd>
        <dt>临时密码</dt><dd><code>{{ receipt.temporaryPassword }}</code></dd>
        <dt>登录地址</dt><dd><code>{{ receipt.loginPath }}</code></dd>
        <dt>角色</dt><dd>{{ roleLabels[receipt.roleCode] }}</dd>
      </dl>
      <button type="button" class="button neutral small" @click="receipt = undefined">已保存，关闭回执</button>
    </section>

    <section class="panel admin-filters" aria-label="筛选用户">
      <label>搜索<input v-model="filters.q" type="search" placeholder="用户名、姓名或主体名称" /></label>
      <label>角色<select v-model="filters.roleCode"><option value="">全部</option><option v-for="(label, code) in roleLabels" :key="code" :value="code">{{ label }}</option></select></label>
      <label>城市<select v-model="filters.cityCode"><option value="">全部</option><option value="330200">宁波市</option><option value="330800">衢州市</option><option value="331000">台州市</option></select></label>
      <label>状态<select v-model="filters.status"><option value="">全部</option><option value="active">正常</option><option value="disabled">已停用</option><option value="expired">已过期</option></select></label>
    </section>

    <p v-if="loading" role="status">正在读取用户…</p>
    <div v-else class="admin-table-wrap">
      <table aria-label="用户列表">
        <thead><tr><th>用户名</th><th>姓名</th><th>角色</th><th>城市</th><th>范围</th><th>状态</th><th>有效期</th><th>操作</th></tr></thead>
        <tbody>
          <tr v-for="user in visibleUsers" :key="user.id">
            <td><code>{{ user.username }}</code></td>
            <td>{{ user.displayName }}</td>
            <td>{{ roleLabels[user.roleCode] }}</td>
            <td>{{ cityLabel(user.cityCode) }}</td>
            <td>{{ user.subjectName || user.areaCode || '-' }}</td>
            <td><span class="admin-status" :data-status="user.status">{{ statusLabels[user.status] }}</span></td>
            <td>{{ formatValidity(user) }}</td>
            <td class="admin-actions">
              <button v-if="user.enabled" type="button" class="button neutral small" @click="setEnabled(user, false)">停用</button>
              <button v-else type="button" class="button neutral small" @click="setEnabled(user, true)">启用</button>
              <button type="button" class="button neutral small" @click="openValidity(user)">设置有效期</button>
            </td>
          </tr>
          <tr v-if="!visibleUsers.length"><td colspan="8">暂无符合条件的用户。</td></tr>
        </tbody>
      </table>
    </div>

    <V2RouteDialog v-if="createOpen" label="创建用户" :width="640" @close="closeCreate">
      <form class="admin-user-form" @submit.prevent="createUser">
        <h2>创建用户</h2>
        <div class="form-grid">
          <label>角色<select v-model="form.roleCode"><option v-for="(label, code) in roleLabels" :key="code" :value="code">{{ label }}</option></select></label>
          <label v-if="cityRole(form.roleCode)">城市<select v-model="form.cityCode"><option v-for="city in cityOptions" :key="city.code" :value="city.code">{{ city.label }}</option></select></label>
          <label v-if="form.roleCode === 'ROLE_REGULATOR'">区县 / 市本级<select v-model="form.areaCode" required :disabled="optionsLoading"><option value="">请选择</option><option v-for="area in options.areas" :key="area.code" :value="area.code">{{ area.label }}</option></select></label>
          <label v-if="form.roleCode === 'ROLE_ORG_ADMIN'">机构<select v-model="form.subjectId" required :disabled="optionsLoading"><option value="">请选择机构</option><option v-for="subject in options.subjects" :key="subject.id" :value="subject.id">{{ subject.name }} · {{ subject.district }}</option></select></label>
          <label v-if="form.roleCode === 'ROLE_OPERATOR'">运营单位<select v-model="form.subjectId" required :disabled="optionsLoading"><option value="">请选择单位</option><option v-for="subject in options.subjects" :key="subject.id" :value="subject.id">{{ subject.name }} · {{ subject.district }}</option></select></label>
          <label>用户名<input v-model.trim="form.username" required maxlength="64" placeholder="如 ningbo-admin" /></label>
          <label>姓名<input v-model.trim="form.name" required maxlength="100" /></label>
          <label v-if="roleFields(form.roleCode)">人员编号<input v-model.trim="form.personKey" required maxlength="160" /></label>
        </div>
        <fieldset class="admin-validity">
          <legend>账号有效期</legend>
          <label><input v-model="form.validityMode" type="radio" value="long_term" />长期有效</label>
          <label><input v-model="form.validityMode" type="radio" value="fixed_term" />有效期至（北京时间）</label>
          <input v-if="form.validityMode === 'fixed_term'" v-model="form.validUntil" type="datetime-local" required aria-label="有效期截止时间" />
        </fieldset>
        <p v-if="form.roleCode === 'ROLE_SYS_ADMIN'" class="form-message warning-message">创建超级管理员会授予两城市全部数据、账号和审计权限，请确认必要性。</p>
        <p v-if="failure" class="form-message error-message" role="alert">{{ failure }}</p>
        <div class="form-actions">
          <button type="button" class="button neutral" @click="closeCreate">取消</button>
          <button type="submit" class="button primary" :disabled="saving">{{ saving ? '创建中…' : '创建用户' }}</button>
        </div>
      </form>
    </V2RouteDialog>

    <V2RouteDialog v-if="editing" label="设置有效期" :width="480" @close="editing = undefined">
      <form class="admin-user-form" @submit.prevent="saveValidity">
        <h2>设置有效期 · {{ editing.username }}</h2>
        <fieldset class="admin-validity">
          <legend>有效期模式</legend>
          <label><input v-model="validityEdit.mode" type="radio" value="long_term" />长期有效</label>
          <label><input v-model="validityEdit.mode" type="radio" value="fixed_term" />有效期至（北京时间）</label>
          <input v-if="validityEdit.mode === 'fixed_term'" v-model="validityEdit.until" type="datetime-local" required aria-label="有效期截止时间" />
        </fieldset>
        <p class="muted">更新有效期后，该账号现有会话会立即失效。</p>
        <div class="form-actions">
          <button type="button" class="button neutral" @click="editing = undefined">取消</button>
          <button type="submit" class="button primary">保存有效期</button>
        </div>
      </form>
    </V2RouteDialog>
  </section>
</template>

<style scoped>
.admin-users { display: grid; gap: .8rem; }
.admin-filters { display: flex; flex-wrap: wrap; gap: .75rem; align-items: end; padding: .8rem; }
.admin-filters label { display: grid; gap: .25rem; font-size: .85rem; }
.admin-filters input, .admin-filters select { min-width: 9rem; }
.admin-table-wrap { overflow-x: auto; }
.admin-table-wrap table { width: 100%; border-collapse: collapse; font-size: .86rem; }
.admin-table-wrap th, .admin-table-wrap td { padding: .55rem .5rem; border-bottom: 1px solid #dbe7f3; text-align: left; vertical-align: top; }
.admin-actions { display: flex; flex-wrap: wrap; gap: .3rem; }
.admin-status { display: inline-block; padding: .12rem .4rem; border-radius: 4px; background: #e5f4eb; color: #176346; }
.admin-status[data-status="disabled"] { background: #f0f1f4; color: #566178; }
.admin-status[data-status="expired"] { background: #fdf3da; color: #7f5319; }
.admin-receipt dl { display: grid; grid-template-columns: 6rem 1fr; gap: .35rem .7rem; }
.admin-receipt dt { color: #5b6b82; }
.admin-receipt dd { margin: 0; overflow-wrap: anywhere; }
.admin-user-form { display: grid; gap: .8rem; }
.admin-validity { display: flex; flex-wrap: wrap; gap: .6rem 1rem; align-items: center; border: 1px solid #dbe7f3; border-radius: 8px; padding: .6rem .8rem; }
.admin-validity legend { padding: 0 .25rem; color: #5b6b82; }
</style>
