<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { Cable, Plus, Play, Square } from '@lucide/vue'
import { api } from '../bridge'
import { confirm, fail } from '../state'
import type { Rule, Tab } from '../types'
import RuleEditor from './RuleEditor.vue'
const { tab } = defineProps<{ tab: Tab }>()
const list = ref<Rule[]>([]),
  adding = ref(false)
const kinds: Record<string, string> = { dynamic: '动态 SOCKS5', local: '本地', remote: '远程' }
async function refresh() {
  list.value = (await api<Rule[]>('forward.list', { session: tab.session })) || []
}
async function start(v: Rule) {
  adding.value = false
  await api('forward.start', { session: tab.session, forward: v })
  await refresh()
}
async function stop(v: Rule) {
  if (!(await confirm('停止隧道？', v.listen + ' ' + (v.target || ''), '停止', true))) return
  await api('forward.stop', { session: tab.session, id: v.id })
  await refresh()
}
onMounted(() => refresh().catch(fail))
</script>
<template>
  <div class="flex-pane">
    <div class="toolbar slim">
      <strong>端口转发</strong><small class="grow">添加的临时隧道随会话结束</small
      ><button @click="adding = true"><Plus />新建隧道</button>
    </div>
    <div class="scroll grow">
      <div v-if="!list.length && !tab.profile.rules.length" class="empty mini"><Cable />没有活动的隧道</div>
      <div class="item-row" v-for="v in list" :key="v.id">
        <span class="led online"></span>{{ kinds[v.type]
        }}<span class="grow code selectable">{{ v.listen }} {{ v.target ? ' → ' + v.target : '' }}</span>
        <button @click="stop(v)"><Square />停止</button>
      </div>
      <div
        class="item-row"
        v-for="v in tab.profile.rules.filter((r) => !list.some((a) => a.id === r.id))"
        :key="v.id"
      >
        <span class="led"></span>{{ v.name
        }}<span class="grow code">{{ v.listen }} {{ v.target ? ' → ' + v.target : '' }}</span>
        <button @click="start(v)"><Play />启动</button>
      </div>
    </div>
  </div>
  <RuleEditor live v-if="adding" @done="start" @close="adding = false" />
</template>
