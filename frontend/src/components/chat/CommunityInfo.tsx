import { useEffect, useState } from "react"
import {
  GetCommunityDetails,
  GetCachedCommunityDetails,
  GetCachedAvatar,
  IsChatMuted,
  ToggleChatMute,
  FetchMessagesPaged,
  GetCachedImages,
} from "../../../wailsjs/go/api/Api"
import { api } from "../../../wailsjs/go/models"
import { GoBackIcon } from "../../assets/svgs/header_icons"
import { useChatStore } from "../../store"
function CommunityAvatar({
  avatar,
  name,
  size,
}: {
  avatar?: string
  name: string
  jid?: string
  size: "sm" | "lg"
}) {
  return (
    <div
      className={`${size === "lg" ? "h-20 w-20 rounded-2xl text-2xl" : "h-10 w-10 rounded-xl text-sm"} shrink-0 overflow-hidden bg-emerald-700 text-white flex items-center justify-center`}
    >
      {avatar ? (
        <img src={avatar} alt="" className="h-full w-full object-cover" />
      ) : (
        <span aria-hidden="true">{name.slice(0, 1).toUpperCase()}</span>
      )}
    </div>
  )
}

interface CommunityInfoProps {
  communityJid: string
  fallbackName: string
  fallbackAvatar?: string
  onBack: () => void
  initialTab?: "community" | "announcements"
  onOpenGroup?: (jid: string, name: string, avatar?: string, isAnnouncement?: boolean) => void
}

export function CommunityInfo({
  communityJid,
  fallbackName,
  fallbackAvatar,
  onBack,
  initialTab = "community",
  onOpenGroup,
}: CommunityInfoProps) {
  const [details, setDetails] = useState<api.CommunityDetails | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState(false)
  const [tab, setTab] = useState(initialTab)
  const [muted, setMuted] = useState(false)
  const [muteBusy, setMuteBusy] = useState(false)
  const [recentMedia, setRecentMedia] = useState<Array<{ id: string; url: string }>>([])
  const selectChat = useChatStore(s => s.selectChat)

  useEffect(() => {
    let cancelled = false
    setDetails(null)
    setLoading(true)
    setError(false)
    let hasData = false
    const timeout = window.setTimeout(() => {
      if (!cancelled && !hasData) {
        setLoading(false)
        setError(true)
      }
    }, 5000)
    let networkDone = false
    const requestedAvatars = new Set<string>()
    const avatarURLs = new Map<string, string>()
    const accept = (value: api.CommunityDetails, isNetwork = false) => {
      if (cancelled || (!isNetwork && networkDone)) return
      if (isNetwork) networkDone = true
      hasData = true
      setLoading(false)
      setError(false)
      setDetails(
        api.CommunityDetails.createFrom({
          ...value,
          avatar_url: avatarURLs.get(communityJid) || value.avatar_url,
          announcement: value.announcement
            ? {
                ...value.announcement,
                avatar_url: avatarURLs.get(value.announcement.jid) || value.announcement.avatar_url,
              }
            : undefined,
          groups: value.groups.map(g => ({
            ...g,
            avatar_url: avatarURLs.get(g.jid) || g.avatar_url,
          })),
        }),
      )
      const targets = [
        communityJid,
        value.announcement?.jid,
        ...value.groups.map(g => g.jid),
      ].filter((jid): jid is string => !!jid && !requestedAvatars.has(jid))
      targets.forEach(jid => requestedAvatars.add(jid))
      let next = 0
      const load = async () => {
        while (next < targets.length && !cancelled) {
          const jid = targets[next++]
          try {
            const url = await GetCachedAvatar(jid, false)
            if (!url || cancelled) continue
            avatarURLs.set(jid, url)
            setDetails(current =>
              current
                ? api.CommunityDetails.createFrom({
                    ...current,
                    avatar_url: jid === communityJid ? url : current.avatar_url,
                    announcement:
                      current.announcement?.jid === jid
                        ? { ...current.announcement, avatar_url: url }
                        : current.announcement,
                    groups: current.groups.map(g =>
                      g.jid === jid ? { ...g, avatar_url: url } : g,
                    ),
                  })
                : current,
            )
          } catch {
            /* avatar may be unavailable */
          }
        }
      }
      void Promise.all(Array.from({ length: Math.min(4, targets.length) }, () => load()))
    }
    void GetCachedCommunityDetails(communityJid)
      .then(value => accept(value))
      .catch(() => {})
    void GetCommunityDetails(communityJid)
      .then(value => accept(value, true))
      .catch(() => {
        if (!cancelled && !hasData) {
          setLoading(false)
          setError(true)
        }
      })
    return () => {
      cancelled = true
      window.clearTimeout(timeout)
    }
  }, [communityJid])

  useEffect(() => {
    const jid = details?.announcement?.jid
    if (!jid) return
    let cancelled = false
    void IsChatMuted(jid)
      .then(value => {
        if (!cancelled) setMuted(Boolean(value))
      })
      .catch(() => {})
    void FetchMessagesPaged(jid, 50, 0, "")
      .then(async messages => {
        const ids = messages
          .filter(m => m.Content?.imageMessage)
          .slice(-4)
          .map(m => m.Info.ID)
        if (!ids.length) return
        const urls = await GetCachedImages(ids)
        if (!cancelled)
          setRecentMedia(ids.filter(id => urls[id]).map(id => ({ id, url: urls[id] })))
      })
      .catch(() => {})
    return () => {
      cancelled = true
    }
  }, [details?.announcement?.jid])

  const name = details?.name || fallbackName
  const avatar = details?.avatar_url || fallbackAvatar
  const openGroup = (group: api.CommunityGroup) => {
    if (!group.is_joined) return
    if (onOpenGroup) {
      onOpenGroup(group.jid, group.name, group.avatar_url, group.is_announcement)
      return
    }
    selectChat({
      id: group.jid,
      name: group.name || (group.is_announcement ? "Announcements" : "Group"),
      subtitle: "",
      type: "group",
      avatar: group.avatar_url,
      communityJid,
      communityName: name,
      isCommunityGroup: true,
      isDefaultSubGroup: group.is_announcement,
    })
    onBack()
  }
  const groups = details?.groups || []
  return (
    <div className="flex h-full min-w-0 flex-col bg-light-secondary dark:bg-dark-bg text-light-text dark:text-dark-text">
      <div className="flex items-center gap-3 border-b border-black/5 dark:border-white/10 px-4 py-3">
        <button
          type="button"
          aria-label="Back"
          onClick={onBack}
          className="rounded-full p-2 hover:bg-black/5 dark:hover:bg-white/10"
        >
          <GoBackIcon />
        </button>
        <h2 className="text-lg font-semibold">Community info</h2>
      </div>
      <div className="flex-1 overflow-y-auto">
        <div className="flex flex-col items-center bg-white dark:bg-dark-secondary px-6 py-8 text-center">
          <CommunityAvatar avatar={avatar} name={name} jid={communityJid} size="lg" />
          <h3 className="mt-4 text-xl font-semibold">{name}</h3>
          <p className="mt-1 text-sm text-gray-500 dark:text-gray-400">
            Community ·{" "}
            {details
              ? `${details.groups.length + (details.announcement ? 1 : 0)} groups`
              : "Groups"}
          </p>
        </div>
        {loading && <p className="p-5 text-sm text-gray-500">Loading community info…</p>}
        {error && <p className="p-5 text-sm text-red-500">Could not load community info.</p>}
        {details && (
          <>
            <div
              role="tablist"
              aria-label="Community sections"
              className="flex border-b border-black/10 dark:border-white/10 bg-white dark:bg-dark-secondary"
            >
              {(["community", "announcements"] as const).map(item => (
                <button
                  key={item}
                  type="button"
                  role="tab"
                  aria-selected={tab === item}
                  onClick={() => setTab(item)}
                  className={`flex-1 py-3 text-sm capitalize ${tab === item ? "border-b-2 border-emerald-500 text-emerald-600 dark:text-emerald-400" : "text-gray-500"}`}
                >
                  {item}
                </button>
              ))}
            </div>
            {tab === "announcements" ? (
              <section className="bg-white dark:bg-dark-secondary px-5 py-4 space-y-5">
                <div>
                  <h4 className="font-medium">Media, links and docs</h4>
                  {recentMedia.length ? (
                    <div className="mt-3 flex gap-2 overflow-x-auto">
                      {recentMedia.map(media => (
                        <img
                          key={media.id}
                          src={media.url}
                          alt="Recent announcement media"
                          className="h-20 w-20 shrink-0 rounded object-cover"
                        />
                      ))}
                    </div>
                  ) : (
                    <p className="mt-2 text-sm text-gray-500">
                      No cached media in recent announcements
                    </p>
                  )}
                </div>
                <button
                  type="button"
                  disabled={muteBusy || !details.announcement}
                  onClick={async () => {
                    if (!details.announcement) return
                    setMuteBusy(true)
                    try {
                      await ToggleChatMute(details.announcement.jid, !muted)
                      setMuted(!muted)
                    } catch (err) {
                      console.error("Failed to mute announcements:", err)
                    } finally {
                      setMuteBusy(false)
                    }
                  }}
                  className="flex w-full items-center justify-between py-3 text-left disabled:opacity-50"
                >
                  <span>Mute notifications</span>
                  <span className={muted ? "text-emerald-500" : "text-gray-500"}>
                    {muted ? "On" : "Off"}
                  </span>
                </button>
                <p className="text-sm text-gray-500">
                  Only community admins can send announcements. Members can react to posts.
                </p>
              </section>
            ) : (
              <>
                <section className="mt-2 bg-white dark:bg-dark-secondary p-5">
                  <h4 className="text-sm font-semibold text-emerald-700 dark:text-emerald-400">
                    Description
                  </h4>
                  <p className="mt-2 whitespace-pre-wrap text-sm">
                    {details.topic || "No description"}
                  </p>
                  {details.created_at && (
                    <p className="mt-3 text-xs text-gray-500 dark:text-gray-400">
                      Created {details.created_at}
                    </p>
                  )}
                </section>
                <section className="mt-2 bg-white dark:bg-dark-secondary py-3">
                  <h4 className="px-5 pb-2 text-sm font-semibold text-emerald-700 dark:text-emerald-400">
                    Groups in this community
                  </h4>
                  {details.announcement && (
                    <button
                      type="button"
                      onClick={() => openGroup(details.announcement!)}
                      className="flex w-full items-center gap-3 px-5 py-3 text-left hover:bg-black/5 dark:hover:bg-white/10"
                    >
                      <CommunityAvatar
                        avatar={details.announcement.avatar_url}
                        name={details.announcement.name || "Announcements"}
                        jid={details.announcement.jid}
                        size="sm"
                      />
                      <span>
                        <span className="block font-medium">
                          {details.announcement.name || "Announcements"}
                        </span>
                        <span className="text-xs text-gray-500">Announcements</span>
                      </span>
                    </button>
                  )}
                  {([true, false] as const).map(joined => {
                    const sectionGroups = groups.filter(group => group.is_joined === joined)
                    if (!sectionGroups.length) return null
                    return (
                      <div key={String(joined)}>
                        <h5 className="px-5 py-2 text-xs font-semibold uppercase text-gray-500">
                          {joined ? "Groups you're in" : "Groups you can join"} ·{" "}
                          {sectionGroups.length}
                        </h5>
                        {sectionGroups.map(group => (
                          <button
                            key={group.jid}
                            type="button"
                            onClick={() => openGroup(group)}
                            disabled={!group.is_joined}
                            className="flex w-full items-center gap-3 px-5 py-3 text-left hover:bg-black/5 dark:hover:bg-white/10 disabled:cursor-default disabled:opacity-75"
                          >
                            <CommunityAvatar
                              avatar={group.avatar_url}
                              name={group.name}
                              jid={group.jid}
                              size="sm"
                            />
                            <span>
                              <span className="block font-medium">{group.name || "Group"}</span>
                              <span className="text-xs text-gray-500">
                                {joined ? "Joined group" : "Not joined"}
                              </span>
                            </span>
                          </button>
                        ))}
                      </div>
                    )
                  })}
                  {!details.announcement && groups.length === 0 && (
                    <p className="px-5 py-3 text-sm text-gray-500">No linked groups available.</p>
                  )}
                </section>
              </>
            )}
          </>
        )}
      </div>
    </div>
  )
}
