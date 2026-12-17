<script setup lang="ts">
import { computed, ref, watch, nextTick, onMounted, onUnmounted } from 'vue'
import { ShieldCheck, KeyRound, CheckCircle, AlertTriangle, X } from '@lucide/vue'
import { api } from '../bridge'
import { dialog, popup, questions, toasts, fail, savedLogin, rememberLogin, type MenuAction } from '../state'
import Modal from './Modal.vue'

const answer = ref(''),
  fields = ref<string[]>([]),
  remember = ref(true)
const question = computed(() => questions[0])
watch(
  question,
  (q) => {
    fields.value = (q?.prompts || []).map(() => '')
    remember.value = q?.type === 'host'
  },
  { immediate: true },
)
watch(dialog, (d) => {
  answer.value = d?.initial ?? ''
})
const menuEl = ref<HTMLElement>()
watch(popup, async (p) => {
  if (!p) return
  await nextTick()
  const el = menuEl.value
  if (!el) return
  el.style.left = Math.max(6, Math.min(p.x, innerWidth - el.offsetWidth - 6)) + 'px'
  el.style.top = Math.max(6, Math.min(p.y, innerHeight - el.offsetHeight - 6)) + 'px'
})
function reply(ok: boolean) {
  const q = question.value
  if (!q) return
  if (ok && q.canStore && remember.value) rememberLogin(q, fields.value[0])
  void api('reply', { answer: { id: q.id, ok, remember: remember.value, values: fields.value } }).catch(fail)
  fields.value = []
  questions.shift()
}
function resolve(ok: boolean) {
  const d = dialog.value
  dialog.value = null
  d?.resolve(ok ? answer.value : null)
}
function outside(e: MouseEvent) {
  if (!menuEl.value?.contains(e.target as Node)) popup.value = null
}
function key(e: KeyboardEvent) {
  if (e.key === 'Escape' && popup.value) {
    popup.value = null
    e.stopImmediatePropagation()
  }
}
async function run(action: MenuAction) {
  popup.value = null
  try {
    await action?.run()
  } catch (e) {
    fail(e)
  }
}
onMounted(() => {
  document.addEventListener('mousedown', outside, true)
  window.addEventListener('keydown', key, true)
})
onUnmounted(() => {
  document.removeEventListener('mousedown', outside, true)
  window.removeEventListener('keydown', key, true)
})
</script>
<template>
  <Teleport to="body">
    <div v-if="popup" ref="menuEl" class="popup">
      <template v-for="(act, i) in popup.actions" :key="i">
        <button v-if="act" :disabled="act.disabled" :class="{ danger: act.danger }" @click="run(act)">
          {{ act.name }}
        </button>
        <hr v-else />
      </template>
    </div>
    <div class="toasts">
      <div v-for="(t, i) in toasts" :key="t.id" class="toast" :class="t.type">
        <AlertTriangle v-if="t.type === 'error'" /><CheckCircle v-else /> <span>{{ t.message }}</span
        ><button class="icon" @click="toasts.splice(i, 1)"><X /></button>
      </div>
    </div>
  </Teleport>
  <Modal v-if="dialog" :title="dialog.title" :width="420" :layer="90" @close="resolve(false)">
    <div class="padded stack scroll">
      <div v-if="dialog.body" class="wrap selectable">{{ dialog.body }}</div>
      <input
        v-if="dialog.initial !== undefined"
        v-model="answer"
        autofocus
        @focus="($event.target as HTMLInputElement).select()"
        @keydown.enter.prevent="resolve(true)"
      />
    </div>
    <template #footer
      ><button @click="resolve(false)">取消</button
      ><button :class="dialog.danger ? 'destructive' : 'primary'" @click="resolve(true)">
        {{ dialog.ok }}
      </button></template
    >
  </Modal>
  <Modal
    v-if="question"
    :key="question.id"
    :title="question.type === 'host' ? '确认 SSH 主机指纹' : '身份验证'"
    :width="486"
    :layer="100"
    locked
    @close="reply(false)"
  >
    <template #icon><ShieldCheck v-if="question.host" /><KeyRound v-else /></template>
    <div class="padded stack selectable scroll">
      <template v-if="question.host">
        <p>
          首次连接 <strong>{{ question.host.address }}</strong
          >，请与服务器管理员核对以下指纹。
        </p>
        <div class="codebox">{{ question.host.algorithm }}<br />{{ question.host.fingerprint }}</div>
        <label class="check"><input type="checkbox" v-model="remember" />将已核对的指纹保存在本机</label>
      </template>
      <template v-else>
        <strong v-if="question.user">{{ question.user }}</strong>
        <p class="wrap">{{ question.instruction }}</p>
        <label v-for="(p, i) in question.prompts" :key="i" class="field"
          >{{ p }}
          <input
            :type="question.echo?.[i] ? 'text' : 'password'"
            :autofocus="i === 0"
            v-model="fields[i]"
            autocomplete="off"
            @keydown.enter.prevent="i === fields.length - 1 && reply(true)"
          />
        </label>
        <label class="check" v-if="question.canStore && savedLogin(question.session)"
          ><input type="checkbox" v-model="remember" />连接成功后保存到本机钥匙串</label
        >
      </template>
    </div>
    <template #footer
      ><button @click="reply(false)">取消</button
      ><button class="primary" @click="reply(true)">
        {{ question.host ? '信任并连接' : '继续' }}
      </button></template
    >
  </Modal>
</template>
