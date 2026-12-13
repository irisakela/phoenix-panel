// Live co-editing for the file editor. Everyone who opens the same file
// shares one Yjs document through the panel's websocket and sees the others'
// cursors and names. The panel only relays updates (see internal/collab);
// saving still writes the file to Wings through the normal route.
import * as decoding from 'lib0/decoding'
import * as encoding from 'lib0/encoding'
import { applyAwarenessUpdate, Awareness, encodeAwarenessUpdate } from 'y-protocols/awareness'
import * as Y from 'yjs'

const MSG_SYNC = 0
const MSG_AWARENESS = 1
const MSG_SNAPSHOT = 2

export interface CollabUser {
  name: string
  color: string
  colorLight: string
  readOnly?: boolean
}

export interface CollabPeer extends CollabUser {
  clientId: number
}

export type CollabStatus = 'connecting' | 'live' | 'reconnecting'

type CollabEvent =
  | { type: 'status' }
  | { type: 'peers' }
  | { type: 'dirty' }
  | { type: 'saved'; by: string }
  // The panel lost the room (for example it restarted): the editor must be
  // rebuilt on the new document.
  | { type: 'reset' }
  | { type: 'error'; message: string }

// hashText is FNV-1a over the UTF-8 bytes, the same as the panel's, so
// everyone can tell whether their copy still matches the saved file.
export function hashText(text: string): string {
  const bytes = new TextEncoder().encode(text)
  let h = 0x811c9dc5
  for (let i = 0; i < bytes.length; i++) {
    h ^= bytes[i]
    h = Math.imul(h, 0x01000193)
  }
  return (h >>> 0).toString(16).padStart(8, '0')
}

export class CollabSession {
  doc!: Y.Doc
  text!: Y.Text
  awareness!: Awareness
  undoManager!: Y.UndoManager
  /** Bumped each time the document is replaced; key the editor on it. */
  generation = 0
  status: CollabStatus = 'connecting'
  user?: CollabUser
  readOnly = true
  dirty = false
  peers: CollabPeer[] = []

  private url: string
  private ws?: WebSocket
  private room?: string
  private synced = false
  private everSynced = false
  private resetPending = false
  private savedHash = ''
  private closed = false
  private retry = 0
  private retryTimer?: ReturnType<typeof setTimeout>
  private dirtyTimer?: ReturnType<typeof setTimeout>
  private listeners = new Set<(e: CollabEvent) => void>()
  // A replaced document's text, put back once the new room has synced.
  private restore?: string

  constructor(url: string) {
    this.url = url
    this.newDoc()
  }

  /** Connects and resolves once the file's shared document has arrived. */
  start(timeoutMs = 8000): Promise<void> {
    return new Promise((resolve, reject) => {
      const timer = setTimeout(() => (off(), this.close(), reject(new Error('timeout'))), timeoutMs)
      const off = this.on((e) => {
        if (e.type === 'status' && this.status === 'live') {
          clearTimeout(timer)
          off()
          resolve()
        } else if (e.type === 'error') {
          clearTimeout(timer)
          off()
          this.close()
          reject(new Error(e.message))
        }
      })
      this.open()
    })
  }

  on(fn: (e: CollabEvent) => void): () => void {
    this.listeners.add(fn)
    return () => this.listeners.delete(fn)
  }

  close() {
    this.closed = true
    clearTimeout(this.retryTimer)
    clearTimeout(this.dirtyTimer)
    this.ws?.close(1000)
    this.awareness.destroy()
    this.undoManager.destroy()
    this.doc.destroy()
  }

  /** Tells the others the file was saved with this text. */
  markSaved(text: string) {
    this.savedHash = hashText(text)
    this.sendJSON({ type: 'saved', hash: this.savedHash })
    this.checkDirty()
  }

  private emit(e: CollabEvent) {
    for (const fn of [...this.listeners]) fn(e)
  }

  private setStatus(s: CollabStatus) {
    if (this.status === s) return
    this.status = s
    this.emit({ type: 'status' })
  }

  private newDoc() {
    if (this.doc) {
      this.awareness.destroy()
      this.undoManager.destroy()
      this.doc.destroy()
    }
    const doc = new Y.Doc()
    this.doc = doc
    this.text = doc.getText('content')
    this.awareness = new Awareness(doc)
    this.undoManager = new Y.UndoManager(this.text)
    if (this.user) this.awareness.setLocalStateField('user', this.user)
    doc.on('update', (update: Uint8Array, origin: unknown) => {
      if (origin !== this && this.synced && !this.readOnly) {
        this.send(MSG_SYNC, update)
      }
      this.scheduleDirty()
    })
    this.awareness.on('update', ({ added, updated, removed }: { added: number[]; updated: number[]; removed: number[] }, origin: unknown) => {
      if (origin === this) return
      const mine = [...added, ...updated, ...removed].includes(doc.clientID)
      if (mine && this.synced) this.send(MSG_AWARENESS, encodeAwarenessUpdate(this.awareness, [doc.clientID]))
    })
    this.awareness.on('change', () => this.updatePeers())
  }

  private open() {
    if (this.closed) return
    const ws = new WebSocket(this.url)
    ws.binaryType = 'arraybuffer'
    this.ws = ws
    ws.onmessage = (ev) => {
      if (this.ws !== ws) return
      if (typeof ev.data === 'string') this.control(JSON.parse(ev.data))
      else this.binary(new Uint8Array(ev.data as ArrayBuffer))
    }
    ws.onclose = () => {
      if (this.ws !== ws || this.closed) return
      if (!this.everSynced) {
        // Never got in (an old proxy without websockets, or no access):
        // the editor falls back to editing alone.
        this.emit({ type: 'error', message: 'Could not connect.' })
        return
      }
      this.synced = false
      this.setStatus(this.room ? 'reconnecting' : 'connecting')
      this.peers = []
      this.emit({ type: 'peers' })
      // Back off: 1s, 2s, 4s … up to 15s.
      const delay = Math.min(15000, 1000 * 2 ** this.retry++)
      this.retryTimer = setTimeout(() => this.open(), delay)
    }
  }

  private control(m: { type: string; room?: string; first?: boolean; user?: CollabUser; readOnly?: boolean; savedHash?: string; by?: string; hash?: string; message?: string }) {
    switch (m.type) {
      case 'welcome': {
        if (this.everSynced && m.room !== this.room) {
          // A different room (the panel restarted, or everyone was away
          // too long): our document's history does not match the new one,
          // so start a fresh document and, if we had unsaved changes and
          // are the first one back, put our text back once it has synced.
          this.restore = this.dirty && m.first && !m.readOnly ? this.text.toString() : undefined
          this.newDoc()
          this.generation++
          this.resetPending = true
        }
        this.room = m.room
        this.user = m.user
        this.readOnly = !!m.readOnly
        this.savedHash = m.savedHash ?? ''
        if (m.user) this.awareness.setLocalStateField('user', m.user)
        break
      }
      case 'synced': {
        const reconnected = this.everSynced && !this.resetPending
        this.synced = true
        this.everSynced = true
        this.retry = 0
        if (!this.readOnly) {
          if (this.restore !== undefined) {
            const text = this.restore
            this.restore = undefined
            if (text !== this.text.toString()) {
              this.doc.transact(() => {
                this.text.delete(0, this.text.length)
                this.text.insert(0, text)
              })
            }
          } else if (reconnected) {
            // Same room: send everything, so edits made while offline arrive.
            this.send(MSG_SYNC, Y.encodeStateAsUpdate(this.doc))
          }
        }
        this.send(MSG_AWARENESS, encodeAwarenessUpdate(this.awareness, [this.doc.clientID]))
        this.setStatus('live')
        this.checkDirty()
        if (this.resetPending) {
          this.resetPending = false
          this.emit({ type: 'reset' })
        }
        break
      }
      case 'saved':
        this.savedHash = m.hash ?? ''
        this.checkDirty()
        this.emit({ type: 'saved', by: m.by ?? '' })
        break
      case 'compact':
        this.send(MSG_SNAPSHOT, Y.encodeStateAsUpdate(this.doc))
        break
      case 'error':
        this.emit({ type: 'error', message: m.message ?? 'error' })
        break
    }
  }

  private binary(data: Uint8Array) {
    if (data.length === 0) return
    const body = data.subarray(1)
    switch (data[0]) {
      case MSG_SYNC: {
        const dec = decoding.createDecoder(body)
        this.doc.transact(() => {
          while (decoding.hasContent(dec)) Y.applyUpdate(this.doc, decoding.readVarUint8Array(dec), this)
        }, this)
        break
      }
      case MSG_AWARENESS:
        applyAwarenessUpdate(this.awareness, body, this)
        break
    }
  }

  private send(type: number, payload: Uint8Array) {
    if (this.ws?.readyState !== WebSocket.OPEN) return
    const enc = encoding.createEncoder()
    encoding.writeUint8(enc, type)
    encoding.writeUint8Array(enc, payload)
    this.ws.send(encoding.toUint8Array(enc))
  }

  private sendJSON(v: unknown) {
    if (this.ws?.readyState === WebSocket.OPEN) this.ws.send(JSON.stringify(v))
  }

  private updatePeers() {
    const peers: CollabPeer[] = []
    this.awareness.getStates().forEach((state, clientId) => {
      const user = (state as { user?: CollabUser }).user
      if (clientId !== this.doc.clientID && user?.name) peers.push({ ...user, clientId })
    })
    peers.sort((a, b) => a.clientId - b.clientId)
    const same = peers.length === this.peers.length && peers.every((p, i) => p.clientId === this.peers[i].clientId && p.name === this.peers[i].name)
    this.peers = peers
    if (!same) this.emit({ type: 'peers' })
  }

  private scheduleDirty() {
    if (this.dirtyTimer) return
    this.dirtyTimer = setTimeout(() => {
      this.dirtyTimer = undefined
      this.checkDirty()
    }, 200)
  }

  private checkDirty() {
    if (this.closed) return
    const dirty = hashText(this.text.toString()) !== this.savedHash
    if (dirty !== this.dirty) {
      this.dirty = dirty
      this.emit({ type: 'dirty' })
    }
  }
}
