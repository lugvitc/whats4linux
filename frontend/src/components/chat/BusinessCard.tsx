import { useRef, useState } from "react"
import { store, api } from "../../../wailsjs/go/models"
import { SendMessage } from "../../../wailsjs/go/api/Api"
import { BrowserOpenURL, ClipboardSetText } from "../../../wailsjs/runtime/runtime"

export function BusinessCard({
  card,
  chatId,
  messageId,
  fromMe,
  canReply,
}: {
  card: store.BusinessMessage
  chatId: string
  messageId: string
  fromMe: boolean
  canReply: boolean
}) {
  const [pending, setPending] = useState(false)
  const busy = useRef(false)
  const [status, setStatus] = useState("")
  const [error, setError] = useState("")
  async function activate(action: store.BusinessAction, index: number) {
    if (busy.current) return
    busy.current = true
    setPending(true)
    setError("")
    setStatus("")
    try {
      if (action.kind === "url") {
        const url = new URL(action.value)
        if (!["https:", "http:"].includes(url.protocol)) throw new Error("Unsupported link")
        BrowserOpenURL(url.href)
      } else if (action.kind === "call") {
        if (!/^\+?[\d ()-]+$/.test(action.value)) throw new Error("Invalid phone number")
        BrowserOpenURL(`tel:${action.value.replace(/[ ()-]/g, "")}`)
      } else if (action.kind === "copy") {
        if (!(await ClipboardSetText(action.value))) throw new Error("Could not copy code")
        setStatus("Copied")
      } else if (action.kind === "reply") {
        await SendMessage(
          chatId,
          api.MessageContent.createFrom({
            type: "business_reply",
            quotedMessageId: messageId,
            businessAction: index,
            businessActionId: action.id,
          }),
        )
        setStatus(`Sent: ${action.label}`)
      }
    } catch (e) {
      setError(String(e))
    } finally {
      busy.current = false
      setPending(false)
    }
  }
  return (
    <div className="min-w-56 max-w-sm space-y-2">
      {card.title && <div className="font-semibold">{card.title}</div>}
      {card.body && <div className="break-words" dangerouslySetInnerHTML={{ __html: card.body }} />}
      {card.footer && <div className="text-xs opacity-60">{card.footer}</div>}
      <div className="flex flex-col divide-y divide-current/10">
        {card.actions.map((action, i) => (
          <div key={i}>
            {action.section && action.section !== card.actions[i - 1]?.section && (
              <div className="pt-3 text-xs font-semibold opacity-60">{action.section}</div>
            )}
            <button
              type="button"
              className="w-full rounded py-2 px-3 text-center text-emerald-700 dark:text-emerald-300 hover:bg-black/5 disabled:opacity-50 disabled:cursor-default"
              disabled={
                pending ||
                action.kind === "unsupported" ||
                (action.kind === "reply" && (fromMe || !canReply || !action.label))
              }
              onClick={() => void activate(action, i)}
            >
              <span>{action.label || "Option"}</span>
              {action.description && (
                <span className="block text-xs opacity-70">{action.description}</span>
              )}
              {action.kind === "unsupported" && (
                <span className="block text-xs">Use WhatsApp on your phone</span>
              )}
            </button>
          </div>
        ))}
      </div>
      {pending && (
        <p role="status" className="text-xs opacity-70">
          Working…
        </p>
      )}
      {status && (
        <p role="status" className="text-xs opacity-70">
          {status}
        </p>
      )}
      {error && (
        <p role="alert" className="text-xs text-red-600">
          {error}
        </p>
      )}
    </div>
  )
}
