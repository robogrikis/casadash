// ask(): a styled confirmation in place of the browser's confirm(). One
// AskDialog in App.svelte shows them (a native <dialog>: focus moves in and
// back, Escape cancels, it is announced as an alert dialog).
//   if (!(await ask('Remove the widget?'))) return
//   await ask({ title: 'Remove?', text: '…', ok: 'Remove', danger: true })

export type Question = { title?: string; text: string; ok?: string; cancel?: string; danger?: boolean }

class Asker {
  q = $state<Question | null>(null)
  #resolve: ((yes: boolean) => void) | null = null

  ask(q: string | Question): Promise<boolean> {
    this.answer(false) // one at a time: a new question cancels an open one
    this.q = typeof q === 'string' ? { text: q } : q
    return new Promise((r) => (this.#resolve = r))
  }
  answer(yes: boolean) {
    const r = this.#resolve
    this.#resolve = null
    this.q = null
    r?.(yes)
  }
}

export const asker = new Asker()
export const ask = (q: string | Question) => asker.ask(q)
