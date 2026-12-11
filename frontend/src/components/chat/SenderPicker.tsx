import { useMemo, useRef, useState, useEffect } from "react"
import { SearchIcon } from "../../assets/svgs/chat_icons"
import { useCachedAvatar } from "../../lib/useCachedAvatar"

interface SenderOption {
  value: string
  label: string
}

interface SenderPickerProps {
  senders: SenderOption[]
  selected: string
  onSelect: (value: string) => void
  onClose: () => void
}

function SenderRow({
  option,
  selected,
  onSelect,
}: {
  option: SenderOption
  selected: boolean
  onSelect: () => void
}) {
  const avatar = useCachedAvatar(option.value)
  return (
    <button
      type="button"
      onClick={onSelect}
      className="flex w-full items-center gap-3 px-4 py-2 text-left hover:bg-gray-100 dark:hover:bg-white/5"
    >
      <span className="flex h-9 w-9 shrink-0 items-center justify-center overflow-hidden rounded-full bg-gray-300 text-sm font-medium text-white dark:bg-gray-600">
        {avatar ? (
          <img src={avatar} alt="" className="h-full w-full object-cover" />
        ) : (
          (Array.from(option.label)[0] || "?").toUpperCase()
        )}
      </span>
      <span className="min-w-0 flex-1 truncate text-sm">{option.label}</span>
      {selected && (
        <span aria-label="Selected" className="text-[#18aa5c]">
          ✓
        </span>
      )}
    </button>
  )
}

export function SenderPicker({ senders, selected, onSelect, onClose }: SenderPickerProps) {
  const [query, setQuery] = useState("")
  const inputRef = useRef<HTMLInputElement>(null)
  useEffect(() => {
    inputRef.current?.focus()
  }, [])
  const filtered = useMemo(
    () =>
      senders
        .filter(
          sender =>
            sender.label.toLocaleLowerCase().includes(query.trim().toLocaleLowerCase()) ||
            sender.value.includes(query.trim()),
        )
        .slice(0, 40),
    [senders, query],
  )

  return (
    <div className="absolute left-0 top-full z-50 mt-2 w-[320px] max-w-[95vw] overflow-hidden rounded-xl border border-gray-200 bg-white text-gray-800 shadow-xl dark:border-white/10 dark:bg-[#202323] dark:text-gray-100">
      <div className="flex items-center justify-between px-4 py-3">
        <h3 className="text-sm font-medium">Messages from</h3>
        <button
          type="button"
          onClick={onClose}
          aria-label="Close sender picker"
          className="text-gray-500 hover:text-gray-800 dark:hover:text-white"
        >
          ✕
        </button>
      </div>
      <div className="mx-3 mb-2 flex items-center gap-2 rounded-full bg-gray-100 px-3 py-2 text-gray-500 dark:bg-[#2a2d2d] dark:text-gray-400">
        <SearchIcon />
        <input
          ref={inputRef}
          value={query}
          onChange={event => setQuery(event.target.value)}
          onKeyDown={event => {
            if (event.key === "Escape") {
              event.stopPropagation()
              onClose()
            }
          }}
          placeholder="Search people"
          aria-label="Search people"
          className="min-w-0 flex-1 bg-transparent text-sm text-gray-800 outline-none dark:text-gray-100"
        />
      </div>
      <div className="max-h-72 overflow-y-auto pb-2">
        {!query && (
          <button
            type="button"
            onClick={() => onSelect("")}
            className="flex w-full items-center gap-3 px-4 py-2 text-left hover:bg-gray-100 dark:hover:bg-white/5"
          >
            <span className="flex h-9 w-9 shrink-0 items-center justify-center rounded-full bg-gray-200 text-gray-500 dark:bg-gray-700 dark:text-gray-300">
              ◎
            </span>
            <span className="flex-1 text-sm">Anyone</span>
            {!selected && <span className="text-[#18aa5c]">✓</span>}
          </button>
        )}
        {filtered.map(option =>
          option.value === "me" ? (
            <button
              key={option.value}
              type="button"
              onClick={() => onSelect(option.value)}
              className="flex w-full items-center gap-3 px-4 py-2 text-left hover:bg-gray-100 dark:hover:bg-white/5"
            >
              <span className="flex h-9 w-9 shrink-0 items-center justify-center rounded-full bg-[#18aa5c] text-sm font-medium text-white">
                Y
              </span>
              <span className="flex-1 text-sm">You</span>
              {selected === option.value && <span className="text-[#18aa5c]">✓</span>}
            </button>
          ) : (
            <SenderRow
              key={option.value}
              option={option}
              selected={selected === option.value}
              onSelect={() => onSelect(option.value)}
            />
          ),
        )}
        {filtered.length === 0 && (
          <p className="px-4 py-4 text-center text-sm text-gray-500">No people found</p>
        )}
        {!query && senders.length > 40 && (
          <p className="px-4 py-2 text-xs text-gray-500">Search to find more people</p>
        )}
      </div>
    </div>
  )
}
