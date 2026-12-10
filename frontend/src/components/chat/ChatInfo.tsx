import { CommunityInfo } from "./CommunityInfo"
import { useEffect, useState, useCallback } from "react"
import { UserAvatar } from "../../assets/svgs/chat_icons"
import {
  Mediaicon,
  BlockIcon,
  ExitGroupIcon,
  MuteIcon,
  DisappearingMessagesIcon,
  ReportIcon,
} from "../../assets/svgs/chat_info_icons"
import { GetProfile, GetGroupInfo, IsChatMuted, ToggleChatMute } from "../../../wailsjs/go/api/Api"
import { api } from "../../../wailsjs/go/models"
import { EventsOn } from "../../../wailsjs/runtime/runtime"
import { GoBackIcon } from "../../assets/svgs/header_icons"
import ToggleButton from "../settings/ToggleButton"
import { useMuteStore } from "../../store/useMuteStore"

interface ChatInfoProps {
  chatId: string
  chatName: string
  chatType: "group" | "contact"
  chatAvatar?: string
  communityJid?: string
  communityName?: string
  communityAvatar?: string
  isCommunityInfoDirect?: boolean
  isOpen: boolean
  onClose: () => void
}

export function ChatInfo({
  chatId,
  chatName,
  chatType,
  chatAvatar,
  communityJid,
  communityName,
  communityAvatar,
  isCommunityInfoDirect = false,
  isOpen,
  onClose,
}: ChatInfoProps) {
  const [contactInfo, setContactInfo] = useState<api.Contact | null>(null)
  const [groupInfo, setGroupInfo] = useState<api.Group | null>(null)
  const [loading, setLoading] = useState(true)
  const [showAllParticipants, setShowAllParticipants] = useState(false)
  const [muted, setMutedState] = useState(false)
  const [muteBusy, setMuteBusy] = useState(false)
  const [showCommunity, setShowCommunity] = useState(false)
  const MAX_VISIBLE = 10

  useEffect(() => {
    if (isOpen) {
      setShowCommunity(false)
      setShowAllParticipants(false)
    }
  }, [isOpen, chatId])

  // Load mute state when the panel opens and keep it fresh via runtime events.
  useEffect(() => {
    if (!isOpen || !chatId) return

    let cancelled = false

    IsChatMuted(chatId)
      .then(isMuted => {
        if (cancelled) return
        setMutedState(!!isMuted)
        // Teach the chat-list store lazily so rows show the muted bell.
        useMuteStore.getState().setMuted(chatId, !!isMuted)
      })
      .catch(err => {
        console.error("Failed to load mute state:", err)
      })

    const unsub = EventsOn("wa:chat_mute_update", (data: { chatId: string; muted: boolean }) => {
      if (data?.chatId === chatId) {
        setMutedState(!!data.muted)
      }
    })

    return () => {
      cancelled = true
      unsub()
    }
  }, [isOpen, chatId])

  const handleToggleMute = useCallback(async () => {
    if (muteBusy) return
    const next = !muted

    // Optimistic update (panel + chat-list store), revert on failure.
    setMuteBusy(true)
    setMutedState(next)
    useMuteStore.getState().setMuted(chatId, next)
    try {
      await ToggleChatMute(chatId, next)
    } catch (err) {
      console.error("Failed to toggle chat mute:", err)
      setMutedState(!next)
      useMuteStore.getState().setMuted(chatId, !next)
    } finally {
      setMuteBusy(false)
    }
  }, [chatId, muted, muteBusy])

  const loadInfo = useCallback(async () => {
    // Don't re-fetch if we already have the data for this chat
    if (chatType === "group" && groupInfo?.group_name) return
    if (chatType === "contact" && contactInfo?.jid === chatId) return

    setLoading(true)
    try {
      if (chatType === "group") {
        const info = await GetGroupInfo(chatId)
        setGroupInfo(info)
      } else {
        const info = await GetProfile(chatId)
        setContactInfo(info)
      }
    } catch (err) {
      console.error("Failed to load chat info:", err)
    } finally {
      setLoading(false)
    }
  }, [chatId, chatType, groupInfo, contactInfo])

  useEffect(() => {
    if (isOpen) {
      loadInfo()
    }
  }, [isOpen, loadInfo])

  const participants = groupInfo?.group_participants ?? []
  const sortedParticipants = participants.sort((a, b) => {
    if (a.is_admin && !b.is_admin) return -1
    if (!a.is_admin && b.is_admin) return 1
    return 0
  })
  const visibleParticipants = showAllParticipants
    ? sortedParticipants
    : sortedParticipants.slice(0, MAX_VISIBLE)
  const hasMore = (groupInfo?.participant_count ?? sortedParticipants.length) > MAX_VISIBLE

  if (!isOpen) return null
  if (communityJid && (isCommunityInfoDirect || showCommunity))
    return (
      <div className="w-full md:w-[46%] md:min-w-[400px] md:max-w-[560px] h-full border-l border-gray-300 dark:border-dark-tertiary">
        <CommunityInfo
          communityJid={communityJid}
          fallbackName={communityName || chatName}
          fallbackAvatar={communityAvatar || chatAvatar}
          initialTab={
            isCommunityInfoDirect && communityJid !== chatId ? "announcements" : "community"
          }
          onBack={isCommunityInfoDirect ? onClose : () => setShowCommunity(false)}
        />
      </div>
    )

  return (
    <div className="w-full md:w-[400px] h-full bg-white dark:bg-dark-secondary border-l border-gray-300 dark:border-dark-tertiary flex flex-col overflow-hidden">
      {/* Header */}
      <div className="flex items-center p-4 bg-light-secondary dark:bg-dark-secondary">
        <button
          onClick={onClose}
          className="p-2 hover:bg-gray-200 dark:hover:bg-dark-tertiary rounded-full transition-colors mr-3"
          aria-label="Close"
        >
          <GoBackIcon />
        </button>
        <h2 className="text-lg font-semibold text-gray-800 dark:text-gray-100">
          {chatType === "group" ? "Group Info" : "Contact Info"}
        </h2>
      </div>

      {/* Content */}
      <div className="flex-1 overflow-y-auto">
        {loading ? (
          <div className="flex items-center justify-center h-full">
            <div className="animate-spin rounded-full h-8 w-8 border-b-2 border-green-500" />
          </div>
        ) : (
          <>
            {/* Profile Section */}
            <div className="bg-light-secondary dark:bg-dark-secondary p-6 flex flex-col items-center">
              <div className="w-32 h-32 rounded-full bg-gray-300 dark:bg-gray-600 flex items-center justify-center text-white font-bold text-4xl overflow-hidden mb-4">
                {chatAvatar ? (
                  <img src={chatAvatar} alt={chatName} className="w-full h-full object-cover" />
                ) : (
                  <UserAvatar />
                )}
              </div>
              <h3 className="text-xl font-semibold text-gray-900 dark:text-gray-100 mb-1">
                {chatType === "group"
                  ? groupInfo?.group_name
                  : contactInfo?.full_name || "~ " + contactInfo?.push_name || chatName}
              </h3>
              {chatType === "contact" && contactInfo && (
                <p className="text-sm text-gray-600 dark:text-gray-400">{contactInfo.phno}</p>
              )}
              {chatType === "group" && groupInfo && (
                <p className="text-sm text-gray-600 dark:text-gray-400">
                  Group · {groupInfo.participant_count} participants
                </p>
              )}
            </div>

            {chatType === "group" && communityJid && communityJid !== chatId && (
              <button
                type="button"
                onClick={() => setShowCommunity(true)}
                className="mx-3 my-2 flex w-[calc(100%-1.5rem)] items-center gap-3 rounded-lg border-b border-gray-200 p-4 text-left hover:bg-gray-100 dark:border-dark-tertiary dark:hover:bg-dark-tertiary"
                aria-label={`View groups in ${communityName || "community"}`}
              >
                <div className="h-11 w-11 shrink-0 overflow-hidden rounded-xl bg-emerald-700 text-white flex items-center justify-center">
                  {communityAvatar ? (
                    <img src={communityAvatar} alt="" className="h-full w-full object-cover" />
                  ) : (
                    <span aria-hidden="true">{(communityName || "C").slice(0, 1)}</span>
                  )}
                </div>
                <span className="min-w-0 flex-1">
                  <span className="block truncate font-medium">{communityName || "Community"}</span>
                  <span className="block text-xs text-gray-500 dark:text-gray-400">
                    Community · View groups
                  </span>
                </span>
                <span aria-hidden="true" className="text-gray-400">
                  ›
                </span>
              </button>
            )}

            {/* Group Description */}
            {chatType === "group" && groupInfo?.group_topic && (
              <div className="mx-3 border-y border-gray-200 dark:border-dark-tertiary">
                <div className="p-4">
                  <div
                    className="text-gray-900 dark:text-dark-text text-md break-words whitespace-pre-wrap message-text-content"
                    dangerouslySetInnerHTML={{
                      __html: groupInfo.group_topic_html || groupInfo.group_topic,
                    }}
                  />
                  <p className="text-xs text-gray-500 dark:text-dark-muted mt-2">
                    Group created by{" "}
                    {groupInfo.group_owner.full_name ||
                      groupInfo.group_owner.push_name ||
                      groupInfo.group_owner.phno}
                    , on {new Date(groupInfo.group_created_at).toLocaleDateString()} at{" "}
                    {new Date(groupInfo.group_created_at).toLocaleString("en-US", {
                      hour: "2-digit",
                      minute: "2-digit",
                    })}
                  </p>
                </div>
              </div>
            )}

            {/* About Section for Contacts */}
            {chatType === "contact" && contactInfo && (
              <div className="mx-3 border-b border-gray-200 dark:border-dark-tertiary">
                <div className="p-4">
                  <p className="text-sm text-gray-600 dark:text-gray-400 mb-1">About</p>
                  <p className="text-gray-900 dark:text-gray-100">{"No about info"}</p>
                </div>
              </div>
            )}

            {/* Phone Number for Contacts */}
            {chatType === "contact" && contactInfo && (
              <div className="mx-3 border-b border-gray-200 dark:border-dark-tertiary">
                <div className="p-4">
                  <p className="text-sm text-gray-600 dark:text-gray-400 mb-1">Phone</p>
                  <p className="text-gray-900 dark:text-gray-100">{contactInfo.phno}</p>
                </div>
              </div>
            )}

            {/* Media, links, and docs */}
            <div className="mx-3 border-b border-gray-200 dark:border-dark-tertiary">
              <div className="w-full p-4  flex items-center gap-3">
                <Mediaicon />
                <span className="text-gray-900 dark:text-gray-100">Media, links and docs</span>
              </div>

              <div className="p-4">
                <p className="text-sm text-gray-600 dark:text-gray-400 text-center">
                  No media available
                </p>
              </div>
            </div>

            {/* Mute notifications */}
            <div className="mx-3 border-b border-gray-200 dark:border-dark-tertiary">
              <button
                onClick={handleToggleMute}
                disabled={muteBusy}
                className="w-full p-4 flex items-center rounded-xl m-2 justify-between hover:bg-gray-100 dark:hover:bg-dark-tertiary transition-colors disabled:opacity-60"
              >
                <div className="flex items-center gap-3">
                  <MuteIcon />
                  <span className="text-gray-900 dark:text-gray-100">Mute notifications</span>
                </div>
                <div onClick={e => e.stopPropagation()}>
                  <ToggleButton isEnabled={muted} onToggle={handleToggleMute} />
                </div>
              </button>

              {/* Disappearing messages */}
              <button className="w-full p-4 flex items-center rounded-xl m-2 justify-between hover:bg-gray-100 dark:hover:bg-dark-tertiary transition-colors">
                <div className="flex items-center gap-3">
                  <DisappearingMessagesIcon />
                  <div className="flex-1 text-left">
                    <p className="text-gray-900 dark:text-gray-100">Disappearing messages</p>
                    <p className="text-sm text-gray-600 dark:text-gray-400">Off</p>
                  </div>
                </div>
              </button>
            </div>

            {/* Group Participants */}
            {chatType === "group" && groupInfo && (
              <div className="mx-3 border-b border-gray-200 dark:border-dark-tertiary">
                <span className="w-full p-4 flex items-center justify-between transition-colors">
                  <span className="text-gray-900 dark:text-gray-100">
                    {groupInfo.participant_count} members
                  </span>
                </span>

                <div className="max-h-96 overflow-y-auto">
                  {visibleParticipants.map((participant: any) => (
                    <div
                      key={participant.contact.jid}
                      className="flex items-center gap-3 p-3 rounded-xl m-2 hover:bg-gray-100 dark:hover:bg-dark-tertiary"
                    >
                      <div className="w-10 h-10 rounded-full bg-gray-300 dark:bg-gray-600 flex items-center justify-center text-white font-bold overflow-hidden">
                        {participant.contact.avatar_url ? (
                          <img
                            src={participant.contact.avatar_url}
                            alt={participant.contact.push_name}
                            className="w-full h-full object-cover"
                          />
                        ) : (
                          <UserAvatar />
                        )}
                      </div>

                      <div className="flex-1">
                        <p className="text-gray-900 dark:text-gray-100 font-medium">
                          {participant.contact.full_name || "~ " + participant.contact.push_name}
                        </p>
                        <p className="text-sm text-gray-600 dark:text-gray-400">
                          {participant.contact.phno}
                        </p>
                      </div>

                      {participant.is_admin && (
                        <span className="text-xs px-3 py-1 rounded-full bg-green-100 text-green-800 dark:bg-green-900/30 dark:text-[#C8ECC5]">
                          Group admin
                        </span>
                      )}
                    </div>
                  ))}

                  {hasMore && !showAllParticipants && (
                    <button
                      onClick={() => setShowAllParticipants(true)}
                      className="w-full p-3 text-sm font-medium text-blue-600 dark:text-green hover:bg-gray-100 dark:hover:bg-dark-tertiary"
                    >
                      View all members ({groupInfo.participant_count - MAX_VISIBLE} more)
                    </button>
                  )}
                </div>
              </div>
            )}
            {/* Block/Report (for contacts) */}
            {chatType === "contact" && (
              <div className="mx-3 border-b border-gray-200 dark:border-dark-tertiary">
                <button className="w-full p-4 flex items-center gap-3 hover:bg-gray-100 dark:hover:bg-dark-tertiary transition-colors text-red-600 dark:text-red-400">
                  <BlockIcon />
                  <span>Block {contactInfo?.full_name || contactInfo?.phno || "contact"}</span>
                </button>
                <button className="w-full p-4 flex items-center gap-3 hover:bg-gray-100 dark:hover:bg-dark-tertiary transition-colors text-red-600 dark:text-red-400">
                  <ReportIcon />
                  <span>Report contact</span>
                </button>
              </div>
            )}

            {/* Exit group (for groups) */}
            {chatType === "group" && (
              <div className="mx-3 border-b border-gray-200 dark:border-dark-tertiary">
                <button className="w-full p-4 flex items-center gap-3 hover:bg-gray-100 dark:hover:bg-dark-tertiary transition-colors text-red-600 dark:text-red-400">
                  <ExitGroupIcon />
                  <span>Exit group</span>
                </button>
              </div>
            )}
          </>
        )}
      </div>
    </div>
  )
}
