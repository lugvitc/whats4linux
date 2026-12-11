import { useEffect, useState, useRef, useCallback, useMemo } from "react"
import {
  SendMessage,
  FetchMessagesPaged,
  FetchMessageWindow,
  FetchMessagesAfter,
  GetPinnedMessages,
  SendChatPresence,
  GetGroupInfo,
  GetProfile,
  MarkRead,
  PlaceCall,
} from "../../wailsjs/go/api/Api"
import { preloadImages, visibleImageIDs } from "../components/chat/MediaContent"
import { store } from "../../wailsjs/go/models"
import { EventsOn } from "../../wailsjs/runtime/runtime"
import { useMessageStore, useUIStore, useChatStore } from "../store"
import { MessageList, type MessageListHandle } from "../components/chat/MessageList"
import { ChatHeader } from "../components/chat/ChatHeader"
import { ChatSearch } from "../components/chat/ChatSearch"
import { ChatInput } from "../components/chat/ChatInput"
import { ChatInfo } from "../components/chat/ChatInfo"
import { PollVotesSidebar } from "../components/chat/PollVotesSidebar"
import clsx from "clsx"
import { dayKey, formatPhone } from "../lib/utils"
import gsap from "gsap"
import { useGSAP } from "@gsap/react"
import { getEase } from "../store/useEaseStore"

interface ChatDetailProps {
  chatId: string
  chatName: string
  chatAvatar?: string
  onBack?: () => void
  initialAnnouncement?: boolean
}

const PAGE_SIZE = 50
// Virtuoso needs a stable, large starting index so it can decrement as older
// messages are prepended, keeping the scroll position anchored.
const START_INDEX = 1_000_000

function prependedRowCount(current: store.DecodedMessage[], added: store.DecodedMessage[]): number {
  let separators = 0
  let previousDay = ""
  for (const message of added) {
    const day = message.Info?.Timestamp ? dayKey(message.Info.Timestamp) : ""
    if (day && day !== previousDay) separators++
    previousDay = day
  }
  const oldDay = current[0]?.Info?.Timestamp ? dayKey(current[0].Info.Timestamp) : ""
  if (previousDay && previousDay === oldDay) separators--
  return added.length + separators
}

function blobToDataURL(blob: Blob): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader()
    reader.onload = () => resolve(reader.result as string)
    reader.onerror = () => reject(reader.error)
    reader.readAsDataURL(blob)
  })
}

export function ChatDetail({
  chatId,
  chatName,
  chatAvatar,
  onBack,
  initialAnnouncement = false,
}: ChatDetailProps) {
  const {
    messages,
    setMessages,
    updateMessage,
    prependMessages,
    setActiveChatId,
    addPendingMessage,
    updatePendingMessageToSent,
  } = useMessageStore()
  const {
    setTypingIndicator,
    showEmojiPicker,
    setShowEmojiPicker,
    chatInfoOpen,
    setChatInfoOpen,
    pollResultsFor,
    setPollResultsFor,
  } = useUIStore()
  const { chatsById, selectedChat } = useChatStore()

  const chatMessages = messages[chatId] || []
  const [inputText, setInputText] = useState("")
  const [pastedImage, setPastedImage] = useState<string | null>(null)
  const [selectedFile, setSelectedFile] = useState<File | null>(null)
  const [selectedFileType, setSelectedFileType] = useState<string>("")
  const [replyingTo, setReplyingTo] = useState<store.DecodedMessage | null>(null)
  const [typingTimeout, setTypingTimeout] = useState<NodeJS.Timeout | null>(null)

  const [mentionableContacts, setMentionableContacts] = useState<any[]>([])
  const [selectedMentions, setSelectedMentions] = useState<any[]>([])
  const [hasMore, setHasMore] = useState(true)
  const [hasNewer, setHasNewer] = useState(false)
  const [isLoadingMore, setIsLoadingMore] = useState(false)
  const [isLoadingNewer, setIsLoadingNewer] = useState(false)
  const [initialLoad, setInitialLoad] = useState(true)
  const [isReady, setIsReady] = useState(false)
  const [isAtBottom, setIsAtBottom] = useState(true)
  const [highlightedMessageId, setHighlightedMessageId] = useState<string | null>(null)
  const [searchOpen, setSearchOpen] = useState(false)
  const [historyWindow, setHistoryWindow] = useState(false)
  const [initialMessageId, setInitialMessageId] = useState<string | null>(null)
  const [listVersion, setListVersion] = useState(0)
  const [isJumping, setIsJumping] = useState(false)
  const [firstItemIndex, setFirstItemIndex] = useState(START_INDEX)
  const sendingRef = useRef(false)
  const activeJumpRef = useRef<number | null>(null)
  const handleSearchSelectRef = useRef<(messageId: string) => Promise<void>>(async () => {})

  const messageListRef = useRef<MessageListHandle>(null)
  const textareaRef = useRef<HTMLTextAreaElement>(null)
  const fileInputRef = useRef<HTMLInputElement>(null)
  const emojiPickerRef = useRef<HTMLDivElement>(null)
  const emojiButtonRef = useRef<HTMLButtonElement>(null)
  const scrollButtonRef = useRef<HTMLButtonElement>(null)
  const sentMediaCache = useRef<Map<string, string>>(new Map())
  const isComposingRef = useRef(false)
  const requestGenerationRef = useRef(0)
  const loadingMoreRef = useRef(false)
  const hasMoreRef = useRef(true)
  const hasNewerRef = useRef(false)
  const historyWindowRef = useRef(false)
  const loadingNewerRef = useRef(false)
  const loadMorePromiseRef = useRef<Promise<store.DecodedMessage[]> | null>(null)
  const initialLoadPromiseRef = useRef<Promise<void> | null>(null)
  const highlightTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null)

  const easeShowRef = useRef(getEase("DropDown", "open"))
  const easeHideRef = useRef(getEase("DropDown", "close"))

  const currentChat =
    chatsById.get(chatId) || (selectedChat?.id === chatId ? selectedChat : undefined)
  const chatType = currentChat?.type || (chatId.endsWith("@g.us") ? "group" : "contact")
  const [chatSubtitle, setChatSubtitle] = useState("")
  const [announcement, setAnnouncement] = useState(
    initialAnnouncement || currentChat?.isDefaultSubGroup || false,
  )
  const [canSend, setCanSend] = useState(!initialAnnouncement)
  const [pinnedMessages, setPinnedMessages] = useState<store.PinnedMessage[]>([])
  // Which pinned message the banner jumps to next (cycles like WhatsApp).
  const pinnedCycleRef = useRef(0)

  const loadPinned = useCallback(async () => {
    try {
      const pins = await GetPinnedMessages(chatId)
      setPinnedMessages(pins || [])
    } catch (err) {
      console.error("Failed to load pinned messages:", err)
      setPinnedMessages([])
    }
  }, [chatId])

  useEffect(() => {
    pinnedCycleRef.current = 0
    loadPinned()
    const unsub = EventsOn("wa:pinned_update", (data: { chatId: string }) => {
      if (data?.chatId === chatId) loadPinned()
    })
    return unsub
  }, [chatId, loadPinned])

  const pinnedIds = useMemo(() => new Set(pinnedMessages.map(p => p.message_id)), [pinnedMessages])

  useEffect(() => {
    setChatSubtitle("")
    setAnnouncement(initialAnnouncement || currentChat?.isDefaultSubGroup || false)
    setCanSend(!(initialAnnouncement || currentChat?.isDefaultSubGroup))
    const loadMentionableContacts = async () => {
      if (chatType === "group") {
        try {
          const groupInfo = await GetGroupInfo(chatId)
          setAnnouncement(groupInfo.is_community_announcement)
          setCanSend(groupInfo.can_send)
          if (groupInfo.is_community_announcement) setChatSubtitle("Announcements")

          // WhatsApp-style participants line under the group name:
          // "You, Alice, ~ Bob, +91 98765 43210, …"
          const participantLabel = (c: any) =>
            c.full_name ||
            (c.push_name ? `~ ${c.push_name}` : "") ||
            c.short ||
            (c.phno ? formatPhone(c.phno) : "")
          try {
            const self = await GetProfile("")
            const others = groupInfo.group_participants
              .map((p: any) => p.contact)
              .filter((c: any) => c && c.phno !== self.phno && c.jid !== self.jid)
            if (!groupInfo.is_community_announcement)
              setChatSubtitle(["You", ...others.map(participantLabel).filter(Boolean)].join(", "))
            setMentionableContacts(others)
          } catch (err) {
            const contacts = groupInfo.group_participants.map((p: any) => p.contact)
            if (!groupInfo.is_community_announcement)
              setChatSubtitle(contacts.map(participantLabel).filter(Boolean).join(", "))
            setMentionableContacts(contacts)
          }
        } catch (error) {
          console.error("Failed to fetch group info:", error)
          if (initialAnnouncement || currentChat?.isDefaultSubGroup) setCanSend(false)
          setMentionableContacts([])
        }
      } else {
        setAnnouncement(false)
        setCanSend(true)
        setMentionableContacts([])
      }
    }
    loadMentionableContacts()
  }, [chatId, chatType, initialAnnouncement])

  const scrollToBottom = useCallback((instant = false) => {
    requestAnimationFrame(() => {
      messageListRef.current?.scrollToBottom(instant ? "auto" : "smooth")
    })
  }, [])

  const handleAtBottomChange = useCallback((atBottom: boolean) => {
    setIsAtBottom(atBottom)
  }, [])

  // Focus the composer as soon as a chat is opened so the user can type
  // immediately (like WhatsApp).
  useEffect(() => {
    textareaRef.current?.focus()
  }, [chatId])

  // ESC: close overlays first (info panel, emoji picker, reply), then leave
  // the chat back to the list.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return
      if (searchOpen) {
        setSearchOpen(false)
        return
      }
      if (chatInfoOpen) {
        setChatInfoOpen(false)
        return
      }
      if (pollResultsFor) {
        setPollResultsFor(null)
        return
      }
      if (showEmojiPicker) {
        setShowEmojiPicker(false)
        return
      }
      if (replyingTo) {
        setReplyingTo(null)
        return
      }
      if (onBack) {
        onBack()
      } else {
        useChatStore.getState().selectChat(null)
      }
    }
    window.addEventListener("keydown", onKey)
    return () => window.removeEventListener("keydown", onKey)
  }, [
    chatInfoOpen,
    showEmojiPicker,
    replyingTo,
    onBack,
    setChatInfoOpen,
    setShowEmojiPicker,
    pollResultsFor,
    setPollResultsFor,
    searchOpen,
  ])

  const activePoll =
    (pollResultsFor && chatMessages.find(m => m.Info?.ID === pollResultsFor)?.poll) || null

  const loadInitialMessages = useCallback(
    async (generation: number) => {
      setInitialLoad(true)
      setIsReady(false)
      const beforeRequest = new Map(
        (useMessageStore.getState().messages[chatId] || []).map(message => [
          message.Info?.ID,
          message,
        ]),
      )
      try {
        const msgs = await FetchMessagesPaged(chatId, PAGE_SIZE, 0, "")
        if (requestGenerationRef.current !== generation) return
        const loadedMsgs = msgs || []

        // Do not let the initial database snapshot overwrite an optimistic or
        // live message that arrived while the request was in flight.
        const current = useMessageStore.getState().messages[chatId] || []
        const currentByID = new Map(current.map(message => [message.Info?.ID, message]))
        const loadedIDs = new Set(loadedMsgs.map(message => message.Info?.ID))
        const merged = loadedMsgs.map(message => {
          const currentMessage = currentByID.get(message.Info?.ID)
          return currentMessage && currentMessage !== beforeRequest.get(message.Info?.ID)
            ? currentMessage
            : message
        })
        for (const message of current) {
          const id = message.Info?.ID
          if (id && !loadedIDs.has(id) && (!beforeRequest.has(id) || message.isPending)) {
            merged.push(message)
          }
        }
        setMessages(chatId, merged)
        preloadImages(visibleImageIDs(merged))
        // A short initial local page doesn't mean the phone has no older
        // history. Keep pagination enabled as long as we have an anchor; the
        // backend will issue an on-demand history-sync request when SQLite is
        // exhausted.
        const more = loadedMsgs.length > 0
        hasMoreRef.current = more
        setHasMore(more)

        requestAnimationFrame(() => {
          if (requestGenerationRef.current !== generation) return
          setIsReady(true)
          setInitialLoad(false)
        })
      } catch (err) {
        if (requestGenerationRef.current !== generation) return
        console.error("Initial load failed:", err)
        setInitialLoad(false)
      }
    },
    [chatId, setMessages],
  )

  const returnToLatest = useCallback(async () => {
    const generation = ++requestGenerationRef.current
    activeJumpRef.current = null
    setIsJumping(false)
    loadingMoreRef.current = false
    loadMorePromiseRef.current = null
    loadingNewerRef.current = false
    hasMoreRef.current = true
    hasNewerRef.current = false
    historyWindowRef.current = false
    setHasMore(true)
    setHasNewer(false)
    setHistoryWindow(false)
    setIsLoadingMore(false)
    setIsLoadingNewer(false)
    setIsAtBottom(true)
    setFirstItemIndex(START_INDEX)
    setInitialMessageId(null)
    setListVersion(version => version + 1)
    const request = loadInitialMessages(generation)
    initialLoadPromiseRef.current = request
    try {
      await request
    } finally {
      if (initialLoadPromiseRef.current === request) initialLoadPromiseRef.current = null
    }
  }, [loadInitialMessages])

  const loadMoreMessages = useCallback((): Promise<store.DecodedMessage[]> => {
    if (loadMorePromiseRef.current) return loadMorePromiseRef.current
    if (!hasMoreRef.current || loadingMoreRef.current) return Promise.resolve([])

    const currentMessages = useMessageStore.getState().messages[chatId] || []
    if (currentMessages.length === 0) return Promise.resolve([])

    const generation = requestGenerationRef.current
    const oldestMessage = currentMessages[0]
    const beforeTimestamp = Math.floor(new Date(oldestMessage.Info.Timestamp).getTime() / 1000)
    loadingMoreRef.current = true
    setIsLoadingMore(true)

    const request = (async () => {
      try {
        const msgs =
          (await FetchMessagesPaged(chatId, PAGE_SIZE, beforeTimestamp, oldestMessage.Info.ID)) ||
          []
        if (requestGenerationRef.current !== generation) return []

        if (msgs.length > 0) {
          // Keep firstItemIndex and the prepended data in the same request
          // generation; a response from an abandoned chat cannot move this list.
          setFirstItemIndex(prev => prev - prependedRowCount(currentMessages, msgs))
          prependMessages(chatId, msgs)
        }
        // A phone backfill may be shorter than one local page. Keep paging
        // while the cursor is still moving to older messages.
        const more = msgs.length > 0
        hasMoreRef.current = more
        setHasMore(more)
        return msgs
      } catch (err) {
        if (requestGenerationRef.current === generation) {
          console.error("Load more failed:", err)
        }
        return []
      }
    })()

    loadMorePromiseRef.current = request
    void request.finally(() => {
      if (loadMorePromiseRef.current === request) loadMorePromiseRef.current = null
      if (requestGenerationRef.current === generation) {
        loadingMoreRef.current = false
        setIsLoadingMore(false)
      }
    })
    return request
  }, [chatId, prependMessages])

  const loadNewerMessages = useCallback(async () => {
    if (!hasNewerRef.current || loadingNewerRef.current) return
    const current = useMessageStore.getState().messages[chatId] || []
    const newest = current[current.length - 1]
    if (!newest?.Info?.ID) return

    const generation = requestGenerationRef.current
    loadingNewerRef.current = true
    setIsLoadingNewer(true)
    try {
      const timestamp = Math.floor(new Date(newest.Info.Timestamp).getTime() / 1000)
      const page = await FetchMessagesAfter(chatId, timestamp, newest.Info.ID)
      if (requestGenerationRef.current !== generation) return
      const existing = useMessageStore.getState().messages[chatId] || []
      const ids = new Set(existing.map(message => message.Info?.ID))
      const additions = (page.messages || []).filter(message => !ids.has(message.Info?.ID))
      if (additions.length) setMessages(chatId, [...existing, ...additions])
      hasNewerRef.current = page.has_newer
      setHasNewer(page.has_newer)
      if (!page.has_newer) {
        historyWindowRef.current = false
        setHistoryWindow(false)
      }
    } catch (err) {
      if (requestGenerationRef.current === generation) console.error("Load newer failed:", err)
    } finally {
      if (requestGenerationRef.current === generation) {
        loadingNewerRef.current = false
        setIsLoadingNewer(false)
      }
    }
  }, [chatId, setMessages])

  const handleQuotedClick = useCallback(
    async (messageId: string) => {
      const generation = requestGenerationRef.current
      if (initialLoadPromiseRef.current) await initialLoadPromiseRef.current
      if (requestGenerationRef.current !== generation) return
      let found = useMessageStore
        .getState()
        .messages[chatId]?.some(message => message.Info?.ID === messageId)
      if (!found && historyWindowRef.current) {
        await handleSearchSelectRef.current(messageId)
        return
      }

      // Pins and replies can point beyond the initial page. Load contiguous
      // older pages until the target is present or history is exhausted.
      while (!found && hasMoreRef.current && requestGenerationRef.current === generation) {
        const page = await loadMoreMessages()
        if (requestGenerationRef.current !== generation || page.length === 0) return
        found = page.some(message => message.Info?.ID === messageId)
      }
      if (!found || requestGenerationRef.current !== generation) return

      requestAnimationFrame(() => {
        requestAnimationFrame(() => {
          if (requestGenerationRef.current !== generation) return
          if (!messageListRef.current?.scrollToMessage(messageId)) return
          setHighlightedMessageId(messageId)
          if (highlightTimerRef.current) clearTimeout(highlightTimerRef.current)
          highlightTimerRef.current = setTimeout(() => {
            setHighlightedMessageId(null)
            highlightTimerRef.current = null
          }, 500)
        })
      })
    },
    [chatId, loadMoreMessages],
  )

  const handleSearchSelect = useCallback(
    async (messageId: string) => {
      const generation = ++requestGenerationRef.current
      activeJumpRef.current = generation
      loadingMoreRef.current = false
      loadMorePromiseRef.current = null
      loadingNewerRef.current = false
      setIsJumping(true)
      try {
        const window = await FetchMessageWindow(chatId, messageId)
        if (requestGenerationRef.current !== generation) return
        if (!window.messages?.some(message => message.Info?.ID === messageId)) {
          throw new Error("Selected message is no longer available")
        }
        historyWindowRef.current = window.has_newer
        hasMoreRef.current = window.has_older
        hasNewerRef.current = window.has_newer
        setHasMore(window.has_older)
        setHasNewer(window.has_newer)
        setHistoryWindow(window.has_newer)
        setIsLoadingMore(false)
        setIsLoadingNewer(false)
        setIsAtBottom(false)
        setFirstItemIndex(START_INDEX)
        setInitialMessageId(messageId)
        setMessages(chatId, window.messages)
        setListVersion(version => version + 1)
        setIsReady(true)
        setInitialLoad(false)
        setHighlightedMessageId(messageId)
        requestAnimationFrame(() => {
          requestAnimationFrame(() => {
            if (requestGenerationRef.current === generation) {
              messageListRef.current?.scrollToMessage(messageId)
            }
          })
        })
        if (highlightTimerRef.current) clearTimeout(highlightTimerRef.current)
        highlightTimerRef.current = setTimeout(() => {
          setHighlightedMessageId(null)
          highlightTimerRef.current = null
        }, 1800)
      } catch (err) {
        if (requestGenerationRef.current === generation) {
          setIsLoadingMore(false)
          setIsLoadingNewer(false)
          setInitialLoad(false)
          setIsReady(true)
        }
        throw err
      } finally {
        if (activeJumpRef.current === generation) {
          activeJumpRef.current = null
          setIsJumping(false)
        }
      }
    },
    [chatId, setMessages],
  )
  handleSearchSelectRef.current = handleSearchSelect

  useEffect(() => {
    if (isAtBottom && !historyWindow) {
      const messageIds = chatMessages.map((m: any) => m?.Info?.ID).filter((id: any) => !!id)
      if (messageIds.length > 0) {
        MarkRead(chatId, messageIds, "read-msg").catch(err => {
          console.error("Failed to mark messages as read:", err)
        })
      }
    }
  }, [isAtBottom, historyWindow, chatId, chatMessages])

  const handleInputChange = (e: React.ChangeEvent<HTMLTextAreaElement>) => {
    const newValue = e.target.value
    setInputText(newValue)
    if (selectedMentions.length > 0) {
      setSelectedMentions(prev =>
        prev.filter(mention => {
          let name = mention.full_name
          if (!name) {
            if (mention.push_name) {
              name = `~ ${mention.push_name}`
            } else {
              name = mention.short || mention.phno
            }
          }
          return newValue.includes(`@${name}`)
        }),
      )
    }

    if (!isComposingRef.current) {
      isComposingRef.current = true
      setTypingIndicator(chatId, true)
      SendChatPresence(chatId, "composing", "").catch(() => {})
    }

    if (typingTimeout) clearTimeout(typingTimeout)
    const timeout = setTimeout(() => {
      isComposingRef.current = false
      SendChatPresence(chatId, "paused", "").catch(() => {})
      setTypingIndicator(chatId, false)
    }, 1500)
    setTypingTimeout(timeout)
  }

  const handleSendMessage = async () => {
    if (
      sendingRef.current ||
      activeJumpRef.current !== null ||
      (!inputText.trim() && !pastedImage && !selectedFile)
    )
      return
    sendingRef.current = true

    const textToSend = inputText
    const imageToSend = pastedImage
    const fileToSend = selectedFile
    const fileTypeToSend = selectedFileType
    const quotedMessageId = replyingTo?.Info.ID
    const mentions = selectedMentions
    setInputText("")
    setPastedImage(null)
    setSelectedFile(null)
    setReplyingTo(null)
    setSelectedMentions([])
    if (historyWindowRef.current) {
      try {
        await returnToLatest()
      } catch (err) {
        console.error("Failed to return to latest messages:", err)
        setInputText(current => current || textToSend)
        sendingRef.current = false
        return
      }
    }

    // Generate a temporary ID for optimistic update
    const tempId = `temp-${Date.now()}-${Math.random()}`

    // Create pending message
    const pendingMessage: any = {
      tempId,
      isPending: true,
      Info: {
        ID: tempId,
        IsFromMe: true,
        Timestamp: new Date().toISOString(),
        PushName: "You",
        Sender: "",
      },
      Content: {},
    }

    // Set content based on message type
    if (imageToSend) {
      pendingMessage.Content = {
        imageMessage: {
          caption: textToSend || "",
          mimetype: "image/png",
          _tempImage: imageToSend,
        },
      }
    } else if (fileToSend) {
      if (fileTypeToSend === "sticker") {
        pendingMessage.Content = {
          stickerMessage: {
            mimetype: fileToSend.type,
            _tempFile: fileToSend,
          },
        }
      } else if (fileTypeToSend === "image") {
        pendingMessage.Content = {
          imageMessage: {
            caption: textToSend || "",
            mimetype: fileToSend.type,
            _tempFile: fileToSend,
          },
        }
      } else if (fileTypeToSend === "video") {
        pendingMessage.Content = {
          videoMessage: {
            caption: textToSend || "",
            mimetype: fileToSend.type,
            _tempFile: fileToSend,
          },
        }
      } else if (fileTypeToSend === "audio") {
        pendingMessage.Content = {
          audioMessage: {
            mimetype: fileToSend.type,
            _tempFile: fileToSend,
          },
        }
      } else {
        pendingMessage.Content = {
          documentMessage: {
            caption: textToSend || "",
            fileName: fileToSend.name,
            mimetype: fileToSend.type,
          },
        }
      }
    } else {
      pendingMessage.Content = {
        conversation: textToSend,
      }
    }

    // Add quoted message if replying
    if (quotedMessageId && replyingTo) {
      const contextInfo = {
        quotedMessage: replyingTo.Content,
        participant: replyingTo.Info.Sender,
        stanzaId: replyingTo.Info.ID,
      }

      if (pendingMessage.Content.conversation) {
        pendingMessage.Content = {
          extendedTextMessage: {
            text: pendingMessage.Content.conversation,
            contextInfo,
          },
        }
        delete pendingMessage.Content.conversation
      } else if (pendingMessage.Content.imageMessage) {
        pendingMessage.Content.imageMessage.contextInfo = contextInfo
      } else if (pendingMessage.Content.videoMessage) {
        pendingMessage.Content.videoMessage.contextInfo = contextInfo
      } else if (pendingMessage.Content.audioMessage) {
        pendingMessage.Content.audioMessage.contextInfo = contextInfo
      } else if (pendingMessage.Content.documentMessage) {
        pendingMessage.Content.documentMessage.contextInfo = contextInfo
      } else if (pendingMessage.Content.stickerMessage) {
        pendingMessage.Content.stickerMessage.contextInfo = contextInfo
      }
    }

    // Add pending message to store immediately
    addPendingMessage(chatId, pendingMessage)

    // Virtuoso follows appended messages when already at the bottom. When the
    // sender is reading older history, explicitly take them to their new post.
    if (!isAtBottom) scrollToBottom(false)

    let processedText = textToSend
    const mentionsToSend: string[] = []
    if (mentions.length > 0) {
      const sortedMentions = [...mentions].sort((a, b) => {
        let nameA = a.full_name
        if (!nameA) nameA = a.push_name ? `~ ${a.push_name}` : a.short || a.phno

        let nameB = b.full_name
        if (!nameB) nameB = b.push_name ? `~ ${b.push_name}` : b.short || b.phno

        return nameB.length - nameA.length
      })

      for (const mention of sortedMentions) {
        let name = mention.full_name
        if (!name) {
          if (mention.push_name) {
            name = `~ ${mention.push_name}`
          } else {
            name = mention.short || mention.phno
          }
        }
        const mentionText = `@${name}`

        if (processedText.includes(mentionText)) {
          const userPart = mention.jid.split("@")[0]
          const replacement = `@${userPart}`

          processedText = processedText.replaceAll(mentionText, replacement)

          mentionsToSend.push(mention.jid)
        }
      }
    }

    try {
      if (imageToSend) {
        const base64 = imageToSend.split(",")[1]
        const mimetype = imageToSend.match(/^data:([^;,]+)/)?.[1] || "image/png"
        await SendMessage(chatId, {
          type: "image",
          clientTempId: tempId,
          base64Data: base64,
          mimetype,
          text: processedText,
          quotedMessageId,
          mentions: mentionsToSend,
        })
      } else if (fileToSend) {
        const dataURL = await blobToDataURL(fileToSend)
        const base64 = dataURL.split(",")[1]
        await SendMessage(chatId, {
          type: fileTypeToSend,
          clientTempId: tempId,
          base64Data: base64,
          mimetype: fileToSend.type || "application/octet-stream",
          fileName: fileToSend.name,
          text: processedText,
          quotedMessageId,
          mentions: mentionsToSend,
        })
      } else {
        await SendMessage(chatId, {
          type: "text",
          clientTempId: tempId,
          text: processedText,
          quotedMessageId,
          mentions: mentionsToSend,
        })
      }
    } catch (err) {
      console.error("Failed to send:", err)
      // Optionally, mark message as failed or remove it
    } finally {
      sendingRef.current = false
    }
  }

  useEffect(() => {
    const generation = ++requestGenerationRef.current
    loadingMoreRef.current = false
    loadMorePromiseRef.current = null
    hasMoreRef.current = true
    hasNewerRef.current = false
    historyWindowRef.current = false
    loadingNewerRef.current = false
    setFirstItemIndex(START_INDEX)
    setHasMore(true)
    setHasNewer(false)
    setHistoryWindow(false)
    setInitialMessageId(null)
    setListVersion(version => version + 1)
    setIsLoadingMore(false)
    setIsLoadingNewer(false)
    setIsJumping(false)
    setIsAtBottom(true)
    setActiveChatId(chatId)
    const initialRequest = loadInitialMessages(generation)
    initialLoadPromiseRef.current = initialRequest
    void initialRequest.finally(() => {
      if (initialLoadPromiseRef.current === initialRequest) initialLoadPromiseRef.current = null
    })
    return () => {
      requestGenerationRef.current++
      loadingMoreRef.current = false
      loadingNewerRef.current = false
      loadMorePromiseRef.current = null
      initialLoadPromiseRef.current = null
      if (highlightTimerRef.current) {
        clearTimeout(highlightTimerRef.current)
        highlightTimerRef.current = null
      }
    }
  }, [chatId, loadInitialMessages, setActiveChatId])

  useEffect(() => {
    // New messages from events still use the old Message format for real-time updates
    // They will be compatible due to the Info and Content structure
    const unsub = EventsOn(
      "wa:new_message",
      (data: { chatId: string; message: any; clientTempId?: string }) => {
        if (data?.chatId === chatId && data.message?.Info?.ID) {
          // Use getState to avoid depending on messages array and causing re-subscriptions
          const currentMessages = useMessageStore.getState().messages[chatId] || []
          if (
            historyWindowRef.current &&
            !currentMessages.some((message: any) => message.Info?.ID === data.message.Info.ID)
          )
            return
          const hasPendingMessage = currentMessages.some((m: any) => m.isPending)

          if (hasPendingMessage && data.message.Info?.IsFromMe && data.clientTempId) {
            const pendingMessages = currentMessages.filter((m: any) => m.isPending)
            const pending = pendingMessages.find((m: any) => m.tempId === data.clientTempId)
            if (pending) {
              for (const body of [
                "imageMessage",
                "videoMessage",
                "audioMessage",
                "stickerMessage",
              ]) {
                const transient =
                  pending.Content?.[body]?._tempImage || pending.Content?.[body]?._tempFile
                if (transient && data.message.Content?.[body]) {
                  data.message.Content[body][
                    transient instanceof File ? "_tempFile" : "_tempImage"
                  ] = transient
                }
              }
              updatePendingMessageToSent(data.chatId, pending.tempId, data.message)
            } else {
              updateMessage(data.chatId, data.message)
            }
          } else {
            updateMessage(data.chatId, data.message)
          }
        }
      },
    )

    return () => unsub()
  }, [chatId, updateMessage, updatePendingMessageToSent])

  useGSAP(() => {
    if (!scrollButtonRef.current) return

    if (isAtBottom && !historyWindow) {
      gsap.to(scrollButtonRef.current, {
        opacity: 0,
        duration: 0.3,
        ease: easeHideRef.current,
      })
    } else {
      gsap.to(scrollButtonRef.current, {
        opacity: 1,
        duration: 0.3,
        ease: easeShowRef.current,
      })
    }
  }, [isAtBottom, historyWindow])

  return (
    <div className="flex h-full min-w-0">
      <div className="flex flex-col flex-1 min-w-0">
        <ChatHeader
          chatName={chatName}
          chatSubtitle={chatSubtitle}
          chatAvatar={chatAvatar}
          onBack={onBack}
          onInfoClick={() => {
            setSearchOpen(false)
            setChatInfoOpen(!chatInfoOpen)
          }}
          onSearchClick={() => {
            setChatInfoOpen(false)
            setSearchOpen(open => !open)
          }}
          onCallClick={
            chatType === "contact"
              ? () => PlaceCall(chatId).catch(err => console.error("place call failed:", err))
              : undefined
          }
        />

        {/* Pinned-messages banner: shows the latest pin, click cycles through
            pins newest-first and jumps to each message (WhatsApp behavior). */}
        {pinnedMessages.length > 0 && (
          <div
            onClick={() => {
              const idx = pinnedCycleRef.current % pinnedMessages.length
              const target = pinnedMessages[pinnedMessages.length - 1 - idx]
              pinnedCycleRef.current = idx + 1
              handleQuotedClick(target.message_id)
            }}
            className="flex items-center gap-2 border-b border-gray-200 bg-light-secondary px-4 py-2 text-sm cursor-pointer dark:border-white/5 dark:bg-dark-bg"
          >
            <svg
              viewBox="0 0 24 24"
              width="16"
              height="16"
              className="shrink-0 fill-current text-[#1b9a58] dark:text-[#21c063]"
            >
              <path d="M16 3a1 1 0 0 1 .95 1.31l-.9 2.72 3.42 3.42a1 1 0 0 1-.21 1.57l-3.62 2.07-1.9 4.75a1 1 0 0 1-1.64.33L9 16.07l-4.29 4.3-1.42-1.42 4.3-4.29-3.1-3.1a1 1 0 0 1 .33-1.64l4.75-1.9 2.07-3.62A1 1 0 0 1 12.5 4z" />
            </svg>
            <span
              className="flex-1 truncate text-gray-700 dark:text-gray-200 [&_*]:inline"
              dangerouslySetInnerHTML={{
                __html: pinnedMessages[pinnedMessages.length - 1].text || "Pinned message",
              }}
            />
            {pinnedMessages.length > 1 && (
              <span className="shrink-0 text-xs text-gray-500 dark:text-[#8696a0]">
                {pinnedMessages.length}
              </span>
            )}
          </div>
        )}

        <div className="flex-1 relative overflow-hidden">
          {/* Static chat wallpaper: painted once behind the list instead of
              scrolling (and repainting) with it — big scroll-perf win. */}
          <div className="chat-wallpaper absolute inset-0 pointer-events-none z-0" />
          {(initialLoad || !isReady || isJumping) && (
            <div className="absolute inset-0 flex items-center justify-center bg-[#efeae2] dark:bg-[#0a0a0a] z-50">
              <div className="animate-spin rounded-full h-8 w-8 border-b-2 border-green-500" />
            </div>
          )}

          <button
            ref={scrollButtonRef}
            onClick={() => {
              if (historyWindow) void returnToLatest()
              else scrollToBottom(false)
            }}
            aria-label={historyWindow ? "Return to latest messages" : "Scroll to latest messages"}
            className="absolute bottom-4 right-8 bg-white dark:bg-received-bubble-dark-bg p-2 rounded-full shadow-lg border border-gray-200 dark:border-gray-700 z-100 hover:bg-gray-100 dark:hover:bg-[#2a3942]"
          >
            <svg
              viewBox="0 0 24 24"
              width="24"
              height="24"
              className="fill-current text-gray-600 dark:text-gray-400"
            >
              <path d="M12 16.17L4.83 9L3.41 10.41L12 19L20.59 10.41L19.17 9L12 16.17Z" />
            </svg>
          </button>

          <div
            className={clsx(
              "relative z-10 h-full w-full",
              (!isReady || initialLoad) && "invisible",
            )}
          >
            <MessageList
              key={`${chatId}:${listVersion}:${isReady ? "ready" : "loading"}`}
              ref={messageListRef}
              chatId={chatId}
              messages={chatMessages}
              firstItemIndex={firstItemIndex}
              sentMediaCache={sentMediaCache}
              onReply={canSend ? setReplyingTo : undefined}
              announcement={announcement}
              canReply={canSend}
              canReact={true}
              onQuotedClick={handleQuotedClick}
              onLoadMore={() => void loadMoreMessages()}
              onLoadNewer={() => void loadNewerMessages()}
              onAtBottomChange={handleAtBottomChange}
              pinnedIds={pinnedIds}
              isLoading={isLoadingMore}
              hasMore={isReady && hasMore}
              hasNewer={isReady && hasNewer}
              isLoadingNewer={isLoadingNewer}
              initialMessageId={initialMessageId}
              historyWindow={historyWindow}
              highlightedMessageId={highlightedMessageId}
            />
          </div>
        </div>
        {!canSend ? (
          <div className="py-4 text-center text-sm text-gray-500 dark:text-gray-400 bg-light-secondary dark:bg-dark-bg">
            Only community admins can send messages
          </div>
        ) : (
          <div className={isJumping ? "pointer-events-none opacity-60" : ""} aria-busy={isJumping}>
            <ChatInput
              chatId={chatId}
              inputText={inputText}
              pastedImage={pastedImage}
              selectedFile={selectedFile}
              selectedFileType={selectedFileType}
              showEmojiPicker={showEmojiPicker}
              textareaRef={textareaRef}
              fileInputRef={fileInputRef}
              emojiPickerRef={emojiPickerRef}
              emojiButtonRef={emojiButtonRef}
              replyingTo={replyingTo}
              mentionableContacts={mentionableContacts}
              onInputChange={handleInputChange}
              onKeyDown={e =>
                e.key === "Enter" && !e.shiftKey && (e.preventDefault(), handleSendMessage())
              }
              onPaste={async e => {
                // Chromium exposes pasted images synchronously via DataTransfer.
                const items = e.clipboardData?.items
                for (const item of items || []) {
                  if (item.type.indexOf("image") !== -1) {
                    const file = item.getAsFile()
                    if (file) {
                      e.preventDefault()
                      setPastedImage(await blobToDataURL(file))
                      return
                    }
                  }
                }

                // WebKitGTK (Wails on Linux) does not put system-clipboard images
                // into DataTransfer, so fall back to the async Clipboard API.
                if (!navigator.clipboard?.read) return
                try {
                  const clipboardItems = await navigator.clipboard.read()
                  for (const clipboardItem of clipboardItems) {
                    const imageType = clipboardItem.types.find(t => t.startsWith("image/"))
                    if (imageType) {
                      const blob = await clipboardItem.getType(imageType)
                      setPastedImage(await blobToDataURL(blob))
                      return
                    }
                  }
                } catch (err) {
                  console.error("Clipboard image read failed:", err)
                }
              }}
              onSendMessage={handleSendMessage}
              onFileSelect={e => {
                const file = e.target.files?.[0]
                if (file) {
                  setSelectedFile(file)
                  const generalType = file.type.split("/")[0]
                  setSelectedFileType(
                    generalType === "image" || generalType === "video" || generalType === "audio"
                      ? generalType
                      : "document",
                  )
                }
              }}
              onRemoveFile={() => {
                setSelectedFile(null)
                setPastedImage(null)
              }}
              onFileTypeChange={setSelectedFileType}
              onEmojiClick={emoji => {
                setInputText(prev => prev + emoji)
                setShowEmojiPicker(false)
              }}
              onToggleEmojiPicker={() => setShowEmojiPicker(!showEmojiPicker)}
              onCancelReply={() => setReplyingTo(null)}
              onMentionAdd={contact => setSelectedMentions(prev => [...prev, contact])}
              selectedMentions={selectedMentions}
            />
          </div>
        )}
      </div>

      {searchOpen && (
        <ChatSearch
          key={chatId}
          chatId={chatId}
          onClose={() => setSearchOpen(false)}
          onSelect={async messageId => {
            await handleSearchSelect(messageId)
            setSearchOpen(false)
          }}
        />
      )}

      <ChatInfo
        chatId={chatId}
        chatName={chatName}
        chatType={chatType}
        chatAvatar={chatAvatar}
        communityName={currentChat?.communityName}
        communityAvatar={currentChat?.communityAvatar}
        communityJid={currentChat?.isCommunityParent ? chatId : currentChat?.communityJid}
        isCommunityInfoDirect={Boolean(currentChat?.isCommunityParent || announcement)}
        isOpen={chatInfoOpen}
        onClose={() => setChatInfoOpen(false)}
      />

      <PollVotesSidebar
        poll={activePoll}
        isOpen={!!pollResultsFor}
        onClose={() => setPollResultsFor(null)}
        chatId={chatId}
        chatType={chatType}
      />
    </div>
  )
}
