<script setup lang="ts">
import { computed, ref } from 'vue'
import {
  ArrowRight,
  ArrowUpFromLine,
  BookOpen,
  ChevronDown,
  FolderOpen,
  History,
  Plus,
  Server,
  SquareTerminal,
  Star,
} from '@lucide/vue'
import { connect, db, fresh, profiles, recent, ui, saveLater } from '../state'
import { date } from '../bridge'
import { readable } from '../palettes'
import { protocols, type Protocol } from '../types'
const raw = ref(''),
  proto = ref<Protocol>('ssh'),
  invalid = ref('')
const displayed = computed(() => {
  const term = raw.value.trim().toLowerCase()
  if (term)
    return profiles.value
      .filter((p) => [p.name, p.host, p.user, p.note].some((s) => s?.toLowerCase().includes(term)))
      .slice(0, 6)
  const favorites = profiles.value.filter((p) => p.favorite)
  return [...favorites, ...recent.value.filter((p) => !p.favorite)].slice(0, 6)
})
function quick() {
  invalid.value = ''
  const text = raw.value.trim()
  const p = fresh(proto.value)
  if (text === '') {
    ui.draft = p
    return
  }
  const match = text.match(
    /^(?:(ssh|sftp|ftp|telnet):\/\/)?(?:([^@:\s]+)@)?(\[[^\]]+\]|[^\s:/@?#]+)(?::(\d+))?$/i,
  )
  if (!match) {
    invalid.value = '请输入 用户名@主机:端口，IPv6 地址请加方括号'
    return
  }
  const item = match[1] ? fresh(match[1].toLowerCase() as Protocol) : p
  item.host = match[3].replace(/^\[|\]$/g, '')
  if (match[4]) item.port = Number(match[4])
  if (!item.port || item.port > 65535) {
    invalid.value = '端口范围是 1 到 65535'
    return
  }
  item.user = match[2] || ''
  if (item.protocol === 'telnet' || item.protocol === 'ftp' || !item.user) {
    ui.draft = item
    return
  }
  void connect(item)
}
function clearRecent() {
  db.profiles.forEach((p) => (p.last = 0))
  saveLater()
}
</script>
<template>
  <div class="welcome scroll">
    <section class="quick">
      <div class="quick-heading">
        <h1>快速连接</h1>
        <button class="text-btn blue" @click="ui.draft = fresh()"><Plus />新建连接</button>
      </div>
      <form class="quick-form" @submit.prevent="quick">
        <label class="protocol-picker">
          <span>{{ proto.toUpperCase() }}</span
          ><ChevronDown />
          <select v-model="proto" aria-label="协议">
            <option value="ssh">SSH</option>
            <option value="sftp">SFTP</option>
            <option value="telnet">Telnet</option>
            <option value="ftp">FTP</option>
          </select>
        </label>
        <input
          v-model="raw"
          placeholder="用户名@主机:端口"
          aria-label="快速连接地址"
          autocomplete="off"
          spellcheck="false"
          @input="invalid = ''"
        />
        <button class="primary" type="submit">连接<ArrowRight /></button>
      </form>
      <p v-if="invalid" class="danger">{{ invalid }}</p>
      <div class="quick-actions">
        <button @click="connect(fresh('local'))">
          <span class="quick-icon"><SquareTerminal /></span><span>本地终端</span
          ><kbd>{{ readable(db.settings.shortcuts.local) }}</kbd>
        </button>
        <button @click="ui.manager = true">
          <span class="quick-icon"><FolderOpen /></span><span>连接管理器</span
          ><kbd>{{ readable(db.settings.shortcuts.manager) }}</kbd>
        </button>
        <button @click="ui.importing = true">
          <span class="quick-icon"><ArrowUpFromLine /></span><span>导入连接</span>
        </button>
      </div>
      <div class="recent-title">
        <History /><b class="grow">{{ raw ? '匹配的连接' : '收藏与最近连接' }}</b
        ><button v-if="recent.length && !raw" class="text-btn muted" @click="clearRecent">清空最近</button>
      </div>
      <button v-for="p in displayed" :key="p.id" class="recent-item" @click="connect(p)">
        <Star v-if="p.favorite" class="starred" /><Server v-else class="muted" />
        <b class="ellipsis">{{ p.name }}</b
        ><span class="grow ellipsis muted code"
          >{{ p.user ? p.user + '@' : '' }}{{ p.host || p.device }}</span
        >
        <small>{{ protocols[p.protocol] }}</small
        ><small>{{ date(p.last) }}</small
        ><ArrowRight />
      </button>
      <div v-if="!displayed.length" class="recent-empty">
        <template v-if="raw">没有匹配的已保存连接</template>
        <template v-else>
          <div class="outline-stack">
            <div></div>
            <div></div>
            <div><SquareTerminal /></div>
          </div>
          <span>还没有最近连接</span>
          <small>收藏或打开连接后，可从这里快速访问</small>
        </template>
      </div>
    </section>
    <div class="quick-foot">
      <button class="text-btn muted" @click="ui.about = true"><BookOpen />使用帮助与快捷键</button>
    </div>
  </div>
</template>
