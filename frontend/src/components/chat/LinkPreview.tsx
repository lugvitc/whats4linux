import { useEffect, useRef, useState } from "react"
import { GetLinkPreviewImage } from "../../../wailsjs/go/api/Api"
import { BrowserOpenURL } from "../../../wailsjs/runtime/runtime"
import { LRUCache } from "../../lib/lruCache"

export interface LinkPreviewData {
  url: string
  title: string
  description: string
  has_poster?: boolean
  thumbnail?: string
}

const posterCache = new LRUCache<string, string>(48, 24 * 1024 * 1024, value => value.length)
const posterRequests = new Map<string, Promise<string>>()

function loadPosterOnce(messageId: string) {
  const existing = posterRequests.get(messageId)
  if (existing) return existing
  const request = GetLinkPreviewImage(messageId).finally(() => {
    if (posterRequests.get(messageId) === request) posterRequests.delete(messageId)
  })
  posterRequests.set(messageId, request)
  return request
}

// Renders the WhatsApp link-preview card under a message, if one was stored.
export function LinkPreview({
  messageId,
  preview,
}: {
  messageId: string
  preview?: LinkPreviewData | null
}) {
  const [poster, setPoster] = useState<string>(() => posterCache.get(messageId) ?? "")
  const posterAreaRef = useRef<HTMLDivElement | null>(null)

  useEffect(() => {
    if (!preview?.has_poster || preview.thumbnail || posterCache.has(messageId)) return
    const area = posterAreaRef.current
    if (!area) return
    let cancelled = false
    let timer: ReturnType<typeof setTimeout> | undefined
    let started = false
    const observer = new IntersectionObserver(
      ([entry]) => {
        if (!entry.isIntersecting || started) {
          if (timer && !started) clearTimeout(timer)
          return
        }
        timer = setTimeout(() => {
          started = true
          loadPosterOnce(messageId)
            .then(url => {
              if (!url) return
              posterCache.set(messageId, url)
              if (!cancelled) setPoster(url)
            })
            .catch(() => {})
        }, 200)
      },
      { rootMargin: "150px", threshold: 0.01 },
    )
    observer.observe(area)
    return () => {
      cancelled = true
      observer.disconnect()
      if (timer) clearTimeout(timer)
    }
  }, [messageId, preview?.has_poster, preview?.thumbnail])

  if (!preview) return null

  const image = preview.thumbnail || poster
  const hasImageArea = !!(preview.thumbnail || preview.has_poster)

  let domain = ""
  let safeURL = ""
  try {
    const url = new URL(preview.url)
    if ((url.protocol === "http:" || url.protocol === "https:") && url.hostname) {
      safeURL = url.href
      domain = url.hostname.replace(/^www\./, "")
    }
  } catch {
    /* ignore malformed URL */
  }

  return (
    <div
      role="button"
      tabIndex={safeURL ? 0 : -1}
      onClick={() => safeURL && BrowserOpenURL(safeURL)}
      onKeyDown={event => {
        if (safeURL && (event.key === "Enter" || event.key === " ")) {
          event.preventDefault()
          BrowserOpenURL(safeURL)
        }
      }}
      aria-label={preview.title ? `Open link preview: ${preview.title}` : `Open ${domain}`}
      aria-disabled={!safeURL}
      className="link-preview-card mt-2 block w-full min-w-0 overflow-hidden rounded-xl border border-black/10 bg-black/[0.045] text-left transition-colors hover:bg-black/[0.075] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[#00a884] dark:border-white/10 dark:bg-black/20 dark:hover:bg-black/30"
    >
      {/* Fixed height: an unconstrained image resizes the card (and the row)
          when it decodes, which shakes the virtualized list. */}
      {hasImageArea && (
        <div ref={posterAreaRef} className="h-40 w-full bg-black/10 dark:bg-black/20">
          {image && <img src={image} alt="" className="w-full h-full object-cover" />}
        </div>
      )}
      <div className="px-3 py-2.5">
        {preview.title && (
          <div className="text-sm font-semibold line-clamp-2 leading-snug">{preview.title}</div>
        )}
        {preview.description && (
          <div className="mt-1 text-xs leading-relaxed opacity-75 line-clamp-2">
            {preview.description}
          </div>
        )}
        {domain && (
          <div className="mt-1.5 truncate text-[10px] font-medium uppercase tracking-wide opacity-50">
            {domain}
          </div>
        )}
      </div>
    </div>
  )
}
