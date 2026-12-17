import { createApp } from 'vue'
import App from './App.vue'
import { fail, init } from './state'
import './style.css'

const app = createApp(App)
app.config.errorHandler = (error, _, where) => {
  console.error(where, error)
  fail(error)
}
window.addEventListener('unhandledrejection', (e) => fail(e.reason))
document.addEventListener('contextmenu', (e) => {
  if (!(e.target as HTMLElement).closest('input,textarea,.cm-editor,.selectable')) e.preventDefault()
})
app.mount('#app')
void init()
