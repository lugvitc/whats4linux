import { useEffect, useRef, useState } from "react"
import { FetchContacts, ListMessageSenders, SearchMessages } from "../../../wailsjs/go/api/Api"
import { SearchIcon, CloseIcon } from "../../assets/svgs/chat_icons"
import { formatPhone, phoneFromJID } from "../../lib/utils"
import { DateRangeCalendar, dateLabel } from "./DateRangeCalendar"
import { SenderPicker } from "./SenderPicker"

interface MessageSearchResult {
  message_id: string
  timestamp: number
  snippet: string
}

interface ChatSearchProps {
  chatId: string
  onClose: () => void
  onSelect: (messageId: string) => Promise<void>
}

export function ChatSearch({ chatId, onClose, onSelect }: ChatSearchProps) {
  const [term, setTerm] = useState("")
  const [sender, setSender] = useState("")
  const [senders, setSenders] = useState<{ value: string; label: string }[]>([])
  const [startDate, setStartDate] = useState("")
  const [endDate, setEndDate] = useState("")
  const [showDateFilters, setShowDateFilters] = useState(false)
  const [showSenderPicker, setShowSenderPicker] = useState(false)
  const [results, setResults] = useState<MessageSearchResult[]>([])
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState(false)
  const [navigationError, setNavigationError] = useState(false)
  const inputRef = useRef<HTMLInputElement>(null)
  const filterAnchorRef = useRef<HTMLDivElement>(null)

  const invalidDateRange = Boolean(startDate && endDate && endDate < startDate)

  const dateTimestamp = (date: string, nextDay = false) => {
    if (!date) return 0
    const [year, month, day] = date.split("-").map(Number)
    return Math.floor(new Date(year, month - 1, day + (nextDay ? 1 : 0)).getTime() / 1000)
  }

  useEffect(() => {
    inputRef.current?.focus()
  }, [])

  useEffect(() => {
    if (!showDateFilters && !showSenderPicker) return
    const closeOutside = (event: PointerEvent) => {
      if (!filterAnchorRef.current?.contains(event.target as Node)) {
        setShowDateFilters(false)
        setShowSenderPicker(false)
      }
    }
    document.addEventListener("pointerdown", closeOutside)
    return () => document.removeEventListener("pointerdown", closeOutside)
  }, [showDateFilters, showSenderPicker])

  useEffect(() => {
    let cancelled = false
    Promise.allSettled([ListMessageSenders(chatId), FetchContacts()]).then(
      ([senderResult, contactResult]) => {
        if (cancelled || senderResult.status !== "fulfilled") return
        const contacts = new Map<string, string>()
        if (contactResult.status === "fulfilled") {
          for (const contact of contactResult.value || []) {
            const label = contact.full_name || contact.push_name || contact.short
            if (label) contacts.set(contact.jid, label)
          }
        }
        setSenders(
          (senderResult.value || []).map(value => ({
            value,
            label:
              value === "me"
                ? "You"
                : contacts.get(value) ||
                  (value.endsWith("@lid")
                    ? "Unknown contact"
                    : formatPhone(phoneFromJID(value)) || value),
          })),
        )
      },
    )
    return () => {
      cancelled = true
    }
  }, [chatId])

  useEffect(() => {
    const query = term.trim()
    if (invalidDateRange || (!query && !sender && !startDate && !endDate)) {
      setResults([])
      setLoading(false)
      setError(false)
      setNavigationError(false)
      return
    }

    let cancelled = false
    const fromTimestamp = dateTimestamp(startDate)
    const beforeTimestamp = dateTimestamp(endDate, true)
    setLoading(true)
    setError(false)
    setNavigationError(false)
    const timer = setTimeout(() => {
      SearchMessages(chatId, query, sender, fromTimestamp, beforeTimestamp)
        .then(matches => {
          if (!cancelled) setResults(matches || [])
        })
        .catch(err => {
          if (!cancelled) {
            console.error("Message search failed:", err)
            setError(true)
            setResults([])
          }
        })
        .finally(() => {
          if (!cancelled) setLoading(false)
        })
    }, 300)
    return () => {
      cancelled = true
      clearTimeout(timer)
    }
  }, [chatId, term, sender, startDate, endDate, invalidDateRange])

  return (
    <aside className="flex w-[360px] max-w-[45%] shrink-0 flex-col border-l border-gray-200 bg-light-secondary text-gray-800 dark:border-white/5 dark:bg-dark-bg dark:text-gray-100">
      <div className="flex h-[65px] items-center justify-between border-b border-gray-200 px-4 dark:border-white/5">
        <h2 className="font-medium">Search messages</h2>
        <button
          onClick={onClose}
          aria-label="Close search"
          className="rounded-full p-2 hover:bg-gray-200 dark:hover:bg-dark-tertiary"
        >
          <CloseIcon />
        </button>
      </div>
      <div className="p-4">
        <div ref={filterAnchorRef} className="relative flex items-center gap-1">
          <button
            type="button"
            onClick={() => {
              setShowSenderPicker(false)
              setShowDateFilters(open => !open)
            }}
            aria-label="Choose date range"
            title="Choose date range"
            className="shrink-0 rounded-full p-2 text-gray-600 hover:bg-gray-200 dark:text-gray-300 dark:hover:bg-dark-tertiary"
          >
            <svg
              viewBox="0 0 24 24"
              width="22"
              height="22"
              fill="none"
              stroke="currentColor"
              strokeWidth="2"
              aria-hidden="true"
            >
              <rect x="3" y="5" width="18" height="16" rx="2" />
              <path d="M7 3v4M17 3v4M3 10h18" />
            </svg>
          </button>
          <button
            type="button"
            onClick={() => {
              setShowDateFilters(false)
              setShowSenderPicker(open => !open)
            }}
            aria-label="Filter by sender"
            title="Filter by sender"
            className={`shrink-0 rounded-full p-2 hover:bg-gray-200 dark:hover:bg-dark-tertiary ${sender ? "text-[#18aa5c]" : "text-gray-600 dark:text-gray-300"}`}
          >
            <svg
              viewBox="0 0 24 24"
              width="22"
              height="22"
              fill="none"
              stroke="currentColor"
              strokeWidth="2"
              aria-hidden="true"
            >
              <circle cx="9" cy="8" r="3" />
              <path d="M3 20v-2a6 6 0 0 1 12 0v2M17 8h5M19.5 5.5v5" />
            </svg>
          </button>
          <div className="flex min-w-0 flex-1 items-center gap-2 rounded-full bg-white px-3 py-2 text-gray-500 dark:bg-dark-tertiary dark:text-gray-400">
            <SearchIcon />
            <input
              ref={inputRef}
              value={term}
              onChange={event => setTerm(event.target.value)}
              onKeyDown={event => {
                if (event.key === "Escape") {
                  event.stopPropagation()
                  onClose()
                }
              }}
              placeholder="Search"
              aria-label="Search in chat"
              className="min-w-0 flex-1 bg-transparent text-sm text-gray-800 outline-none placeholder:text-gray-500 dark:text-gray-100"
            />
            {term && (
              <button
                type="button"
                onClick={() => {
                  setTerm("")
                  inputRef.current?.focus()
                }}
                aria-label="Clear message search"
                title="Clear search"
                className="shrink-0 hover:text-gray-700 dark:hover:text-gray-200"
              >
                <CloseIcon />
              </button>
            )}
          </div>
          {showDateFilters && (
            <DateRangeCalendar
              startDate={startDate}
              endDate={endDate}
              onChange={(start, end) => {
                setStartDate(start)
                setEndDate(end)
              }}
              onClose={() => setShowDateFilters(false)}
            />
          )}
          {showSenderPicker && (
            <SenderPicker
              senders={senders}
              selected={sender}
              onSelect={value => {
                setSender(value)
                setShowSenderPicker(false)
              }}
              onClose={() => setShowSenderPicker(false)}
            />
          )}
        </div>
        {(sender || startDate || endDate) && (
          <div className="mt-3 flex flex-wrap gap-2">
            {sender && (
              <span className="inline-flex max-w-full items-center gap-2 rounded-full bg-gray-200 px-3 py-1 text-sm text-gray-700 dark:bg-dark-tertiary dark:text-gray-200">
                <button
                  type="button"
                  onClick={() => {
                    setShowDateFilters(false)
                    setShowSenderPicker(true)
                  }}
                  className="truncate"
                >
                  From{" "}
                  {senders.find(option => option.value === sender)?.label ||
                    (sender === "me" ? "You" : sender)}
                </button>
                <button
                  type="button"
                  onClick={() => setSender("")}
                  aria-label="Clear sender filter"
                  title="Clear sender filter"
                  className="shrink-0 hover:text-gray-900 dark:hover:text-white"
                >
                  <CloseIcon />
                </button>
              </span>
            )}
            {(startDate || endDate) && (
              <div className="inline-flex items-center gap-2 rounded-full bg-gray-200 px-3 py-1 text-sm text-gray-700 dark:bg-dark-tertiary dark:text-gray-200">
                <button
                  type="button"
                  onClick={() => {
                    setShowSenderPicker(false)
                    setShowDateFilters(true)
                  }}
                >
                  {startDate && endDate
                    ? `${dateLabel(startDate)} – ${dateLabel(endDate)}`
                    : startDate
                      ? `From ${dateLabel(startDate)}`
                      : `Through ${dateLabel(endDate)}`}
                </button>
                <button
                  type="button"
                  onClick={() => {
                    setStartDate("")
                    setEndDate("")
                  }}
                  aria-label="Clear date filter"
                  title="Clear date filter"
                  className="hover:text-gray-900 dark:hover:text-white"
                >
                  <CloseIcon />
                </button>
              </div>
            )}
          </div>
        )}
      </div>
      <div className="min-h-0 flex-1 overflow-y-auto" aria-live="polite">
        {loading && <p className="px-4 py-3 text-sm text-gray-500">Searching…</p>}
        {error && <p className="px-4 py-3 text-sm text-red-500">Search failed. Try again.</p>}
        {navigationError && (
          <p className="px-4 py-3 text-sm text-red-500">Could not open that message.</p>
        )}
        {!loading &&
          !error &&
          (term.trim() || sender || startDate || endDate) &&
          results.length === 0 && (
            <p className="px-4 py-3 text-sm text-gray-500">No messages found</p>
          )}
        {!error &&
          results.map(result => (
            <button
              key={result.message_id}
              onClick={() => {
                void onSelect(result.message_id).catch(err => {
                  console.error("Could not open search result:", err)
                  setNavigationError(true)
                })
              }}
              className="block w-full border-b border-gray-200 px-4 py-3 text-left hover:bg-gray-100 dark:border-white/5 dark:hover:bg-dark-tertiary"
            >
              <time className="block text-xs text-gray-500 dark:text-gray-400">
                {new Date(result.timestamp * 1000).toLocaleString()}
              </time>
              <span className="mt-1 block break-words text-sm line-clamp-3">{result.snippet}</span>
            </button>
          ))}
        {!error && results.length === 100 && (
          <p className="px-4 py-3 text-xs text-gray-500">
            Showing the first 100 results. Narrow your search to find more.
          </p>
        )}
      </div>
    </aside>
  )
}
