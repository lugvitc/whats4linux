import { forwardRef, useEffect, useImperativeHandle, useRef, memo, useMemo } from "react"
import { Virtuoso, type VirtuosoHandle, type Components } from "react-virtuoso"
import { store } from "../../../wailsjs/go/models"
import { MessageItem } from "./MessageItem"
import { dayKey, formatDateSeparator } from "../../lib/utils"

const TAG = "date"
type DateSeparatorEntry = { __t: typeof TAG; label: string; key: string }
type RowItem = store.DecodedMessage | DateSeparatorEntry

function isSep(r: RowItem): r is DateSeparatorEntry {
  return r != null && (r as DateSeparatorEntry).__t === TAG
}

interface MessageListProps {
  announcement?: boolean
  canReply?: boolean
  canReact?: boolean
  chatId: string
  messages: store.DecodedMessage[]
  firstItemIndex: number
  sentMediaCache: React.MutableRefObject<Map<string, string>>
  onReply?: (message: store.DecodedMessage) => void
  onQuotedClick?: (messageId: string) => void
  onLoadMore?: () => void
  onLoadNewer?: () => void
  onAtBottomChange?: (atBottom: boolean) => void
  pinnedIds?: Set<string>
  isLoading?: boolean
  hasMore?: boolean
  hasNewer?: boolean
  isLoadingNewer?: boolean
  initialMessageId?: string | null
  historyWindow?: boolean
  highlightedMessageId?: string | null
}

export interface MessageListHandle {
  scrollToBottom: (behavior?: "auto" | "smooth") => void
  scrollToMessage: (messageId: string) => boolean
}

const MemoizedMessageItem = memo(MessageItem)

const OVERSCAN = { top: 800, bottom: 800 }

interface ListContext {
  isLoading?: boolean
}

const ListHeader: Components<RowItem, ListContext>["Header"] = ({ context: ctx }) =>
  ctx?.isLoading ? (
    <div className="flex justify-center py-4">
      <div className="animate-spin h-5 w-5 border-2 border-green-500 rounded-full border-t-transparent" />
    </div>
  ) : null

const ListFooter: Components<RowItem, ListContext>["Footer"] = () => <div className="h-2" />

const listComponents: Components<RowItem, ListContext> = {
  Header: ListHeader,
  Footer: ListFooter,
}

const DateSeparator = memo(function DateSeparator({ label }: { label: string }) {
  return (
    <div className="flex justify-center py-2 select-none">
      <span className="rounded-full bg-white/80 dark:bg-white/10 px-3 py-0.5 text-[11px] font-medium text-gray-500 dark:text-gray-400 shadow-sm">
        {label}
      </span>
    </div>
  )
})
DateSeparator.displayName = "DateSeparator"

export const MessageList = forwardRef<MessageListHandle, MessageListProps>(function MessageList(
  {
    chatId,
    messages,
    firstItemIndex,
    sentMediaCache,
    onReply,
    onQuotedClick,
    onLoadMore,
    onLoadNewer,
    onAtBottomChange,
    pinnedIds,
    isLoading,
    hasMore,
    hasNewer,
    isLoadingNewer,
    initialMessageId,
    historyWindow,
    highlightedMessageId,
    announcement,
    canReply,
    canReact,
  },
  ref,
) {
  const virtuosoRef = useRef<VirtuosoHandle>(null)
  const scrollerRef = useRef<HTMLElement | null>(null)
  const canPageRef = useRef(!historyWindow)
  const scrollDirectionRef = useRef(0)
  const lastScrollTopRef = useRef(0)
  const lastTouchYRef = useRef(0)

  const loadAtEdge = (direction: number) => {
    if (!canPageRef.current) return
    const scroller = scrollerRef.current
    if (!scroller) return
    if (direction < 0 && scroller.scrollTop <= 80 && hasMore && !isLoading) onLoadMore?.()
    if (
      direction > 0 &&
      scroller.scrollHeight - scroller.scrollTop - scroller.clientHeight <= 80 &&
      hasNewer &&
      !isLoadingNewer
    )
      onLoadNewer?.()
  }

  const rows = useMemo<ReadonlyArray<RowItem>>(() => {
    const out: RowItem[] = []
    let prevDay = ""
    for (let i = 0; i < messages.length; i++) {
      const ts = messages[i]?.Info?.Timestamp
      const dk = ts ? dayKey(ts) : ""
      if (dk && dk !== prevDay) {
        prevDay = dk
        out.push({ __t: TAG, label: formatDateSeparator(dk), key: `d_${dk}` })
      }
      out.push(messages[i])
    }
    return out
  }, [messages])

  useImperativeHandle(
    ref,
    () => ({
      scrollToBottom: (behavior: "auto" | "smooth" = "smooth") => {
        virtuosoRef.current?.scrollToIndex({ index: "LAST", align: "end", behavior })
      },
      scrollToMessage: (messageId: string) => {
        const index = rows.findIndex(
          r => !isSep(r) && (r as store.DecodedMessage).Info?.ID === messageId,
        )
        if (index >= 0) {
          virtuosoRef.current?.scrollToIndex({ index, align: "center", behavior: "auto" })
          return true
        }
        return false
      },
    }),
    [rows],
  )

  const initialRowIndex = initialMessageId
    ? rows.findIndex(row => !isSep(row) && row.Info?.ID === initialMessageId)
    : -1

  useEffect(() => {
    const scroller = scrollerRef.current
    if (!scroller) return
    const onWheel = (event: WheelEvent) => {
      canPageRef.current = true
      scrollDirectionRef.current = Math.sign(event.deltaY)
      loadAtEdge(scrollDirectionRef.current)
    }
    const onTouchStart = (event: TouchEvent) => {
      lastTouchYRef.current = event.touches[0]?.clientY ?? 0
    }
    const onTouchMove = (event: TouchEvent) => {
      canPageRef.current = true
      const y = event.touches[0]?.clientY ?? lastTouchYRef.current
      scrollDirectionRef.current = Math.sign(lastTouchYRef.current - y)
      lastTouchYRef.current = y
      loadAtEdge(scrollDirectionRef.current)
    }
    const onPointerDown = (event: PointerEvent) => {
      if (event.target === scroller) canPageRef.current = true
    }
    const onKeyDown = (event: KeyboardEvent) => {
      if (["ArrowUp", "PageUp", "Home"].includes(event.key)) scrollDirectionRef.current = -1
      else if (["ArrowDown", "PageDown", "End"].includes(event.key)) scrollDirectionRef.current = 1
      else return
      canPageRef.current = true
      loadAtEdge(scrollDirectionRef.current)
    }
    const onScroll = () => {
      const top = scroller.scrollTop
      if (top !== lastScrollTopRef.current) {
        scrollDirectionRef.current = Math.sign(top - lastScrollTopRef.current)
        lastScrollTopRef.current = top
      }
      loadAtEdge(scrollDirectionRef.current)
    }
    scroller.addEventListener("wheel", onWheel, { passive: true })
    scroller.addEventListener("touchstart", onTouchStart, { passive: true })
    scroller.addEventListener("touchmove", onTouchMove, { passive: true })
    scroller.addEventListener("pointerdown", onPointerDown)
    scroller.addEventListener("keydown", onKeyDown)
    scroller.addEventListener("scroll", onScroll, { passive: true })
    return () => {
      scroller.removeEventListener("wheel", onWheel)
      scroller.removeEventListener("touchstart", onTouchStart)
      scroller.removeEventListener("touchmove", onTouchMove)
      scroller.removeEventListener("pointerdown", onPointerDown)
      scroller.removeEventListener("keydown", onKeyDown)
      scroller.removeEventListener("scroll", onScroll)
    }
  })

  return (
    <Virtuoso
      ref={virtuosoRef}
      className="h-full w-full virtuoso-scroller"
      data={rows}
      firstItemIndex={firstItemIndex}
      initialTopMostItemIndex={
        initialRowIndex >= 0
          ? { index: initialRowIndex, align: "center" }
          : Math.max(0, rows.length - 1)
      }
      increaseViewportBy={OVERSCAN}
      scrollerRef={element => {
        scrollerRef.current = element instanceof HTMLElement ? element : null
      }}
      // Let Virtuoso probe a real message height. A hard-coded 56px estimate is
      // badly wrong for media and preview cards and causes large corrections.
      // Fires when the user scrolls to the very top -> load older messages.
      startReached={() => {
        if (canPageRef.current && hasMore && !isLoading) onLoadMore?.()
      }}
      endReached={() => {
        if (canPageRef.current && hasNewer && !isLoadingNewer) onLoadNewer?.()
      }}
      atBottomStateChange={atBottom => onAtBottomChange?.(atBottom)}
      followOutput={atBottom => (atBottom && !historyWindow ? "auto" : false)}
      computeItemKey={(_i, r) =>
        isSep(r) ? r.key : ((r as store.DecodedMessage).Info?.ID ?? String(_i))
      }
      context={{ isLoading }}
      components={listComponents}
      itemContent={(absoluteIndex, row) => {
        const idx = absoluteIndex - firstItemIndex
        if (isSep(row)) return <DateSeparator label={row.label} />

        const msg = row as store.DecodedMessage
        const rowIndex = idx - firstItemIndex
        // A date divider starts a fresh visual group even when the same sender
        // has messages on both sides of midnight.
        const prevRow = rowIndex > 0 ? rows[rowIndex - 1] : undefined
        const nextRow = rowIndex + 1 < rows.length ? rows[rowIndex + 1] : undefined
        const prev = prevRow && !isSep(prevRow) ? prevRow : undefined
        const next = nextRow && !isSep(nextRow) ? nextRow : undefined
        const firstInGroup =
          !prev ||
          prev.Info?.IsFromMe !== msg.Info?.IsFromMe ||
          prev.Info?.Sender !== msg.Info?.Sender
        const lastInGroup =
          !next ||
          next.Info?.IsFromMe !== msg.Info?.IsFromMe ||
          next.Info?.Sender !== msg.Info?.Sender

        return (
          <div
            data-message-id={msg.Info?.ID}
            className={firstInGroup ? "w-full pt-2 pb-px" : "w-full py-px"}
          >
            <MemoizedMessageItem
              message={msg}
              chatId={chatId}
              firstInGroup={firstInGroup}
              lastInGroup={lastInGroup}
              pinnedIds={pinnedIds}
              sentMediaCache={sentMediaCache}
              onReply={onReply}
              announcement={announcement}
              canReply={canReply}
              canReact={canReact}
              onQuotedClick={onQuotedClick}
              highlightedMessageId={highlightedMessageId}
            />
          </div>
        )
      }}
    />
  )
})
