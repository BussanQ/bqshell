<script setup lang="ts">
import { reactive, ref } from 'vue'
import { uid } from '../bridge'
import type { Rule } from '../types'
import Modal from './Modal.vue'
const props = defineProps<{ rule?: Rule; live?: boolean }>()
const emit = defineEmits<{ close: []; done: [rule: Rule] }>()
const r = reactive<Rule>({
  id: uid(),
  name: '',
  type: 'local',
  listen: '127.0.0.1:8080',
  target: '127.0.0.1:80',
  enabled: false,
  ...props.rule,
})
const error = ref('')
function submit() {
  if (!r.listen.trim() || (r.type !== 'dynamic' && !r.target.trim())) {
    error.value = '请填写监听地址和目标'
    return
  }
  if (r.type === 'dynamic') r.target = ''
  emit('done', { ...r, name: r.name || r.listen })
}
</script>
<template>
  <Modal
    :title="live ? '启动隧道' : rule ? '编辑隧道' : '添加隧道'"
    :width="426"
    :layer="62"
    @close="emit('close')"
  >
    <form class="padded stack" @submit.prevent="submit">
      <label class="field">名称<input v-model="r.name" placeholder="选填" autofocus /></label>
      <label class="field"
        >类型<select v-model="r.type">
          <option value="local">本地转发</option>
          <option value="remote">远程转发</option>
          <option value="dynamic">动态 SOCKS5</option>
        </select></label
      >
      <label class="field"
        >监听地址和端口<input v-model.trim="r.listen" placeholder="127.0.0.1:8080"
      /></label>
      <label v-if="r.type !== 'dynamic'" class="field"
        >目标地址和端口<input v-model.trim="r.target" placeholder="127.0.0.1:80"
      /></label>
      <p class="muted" v-if="r.type === 'dynamic'">动态代理仅允许本机回环地址。</p>
      <p
        v-else-if="
          !r.listen.startsWith('127.') && !r.listen.startsWith('[::1]') && !r.listen.startsWith('localhost:')
        "
        class="warning"
      >
        非回环监听可能向其他设备开放该端口。
      </p>
      <label v-if="!live" class="check"
        ><input type="checkbox" v-model="r.enabled" />连接成功后自动启动</label
      >
      <span class="danger" v-if="error">{{ error }}</span>
    </form>
    <template #footer
      ><button @click="emit('close')">取消</button
      ><button class="primary" @click="submit">{{ live ? '启动' : '确定' }}</button></template
    >
  </Modal>
</template>
