import { mount } from 'svelte'
import './app.css'
import "./components/widget.css"
import App from './App.svelte'

export default mount(App, { target: document.getElementById('app')! })

// Installed as an app (PWA): an offline page when the server can't be
// reached. Browsers allow service workers only over HTTPS (or localhost).
if ('serviceWorker' in navigator && window.isSecureContext) {
  navigator.serviceWorker.register('/sw.js').catch(() => {})
}
