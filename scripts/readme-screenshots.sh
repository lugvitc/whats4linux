#!/usr/bin/env bash
# Run after scripts/build.sh, with a display available. Every scene uses demo data.
set -euo pipefail
cd "$(dirname "$0")/.."
app=./build/bin/whats4linux
if [[ ! -x "$app" ]]; then
    echo "Build the app with ./scripts/build.sh first." >&2
    exit 1
fi

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir -p "$work"/{screens,channels,forward,group,settings}
export GSK_RENDERER=cairo GDK_SCALE=1 GDK_DPI_SCALE=1 LANGUAGE=en
unset W4L_SHOTS_ONLY W4L_TEST_WINDOW

capture_demo() {
    local name=$1 scenario=$2 theme=$3 size=$4
    shift 4
    "$app" --fake "$scenario" --theme "$theme" --size "$size" \
        --screenshot "$work/screens/$name.png" "$@"
    test -s "$work/screens/$name.png"
}

capture_demo group-chat m3 dark 1280x810 --select 120363025550030001@g.us
capture_demo communities m5 dark 1360x866 --select 120363025550050001@g.us --show m5-community-home
capture_demo media m4 light 1280x892 --select 919800040001@s.whatsapp.net --show media-ready
capture_demo login login light 1280x810
capture_demo reply m3 light 1280x820 --show m3-reply
capture_demo message-info m3 light 1280x810 --select 120363025550030001@g.us --show m3-msginfo
capture_demo contact-share m6 dark 1280x850 --show contact-share
capture_demo gallery m5 dark 1420x866 --show m5-gallery-media
capture_demo lightbox m4 dark 1280x800 --select 919800040001@s.whatsapp.net --show lightbox
capture_demo group-info m5 dark 1420x866 --show m5-info-group
capture_demo members m5 dark 1380x880 --show m5-info-members
capture_demo create-poll m6 light 1280x850 --show poll-dialog
capture_demo poll-results m6 dark 1350x925 --show poll-votes
capture_demo channels m5 light 1280x850 --show m5-channels
capture_demo status m5 dark 1280x850 --show m5-status-list
capture_demo status-viewer m5 dark 1280x850 --show m5-status-image
capture_demo call-devices m6-call dark 1280x800 --select 919800060100@s.whatsapp.net --show call-devices
capture_demo shortcuts m6 dark 1280x850 --show settings-shortcuts
capture_demo notifications m6 light 1280x850 --show settings-notifications

# These views need extra interaction, popover capture or simulated call frames.
W4L_SHOTS_DIR="$work" W4L_CHANNEL_SHOTS="$work/channels" W4L_GROUP_SHOTS="$work/group" \
W4L_FORWARD_SHOTS="$work/forward" W4L_SETTINGS_SHOTS="$work/settings" \
    go test ./internal/ui/gtk -count=1 \
    -run '^Test(AttachShots|CallPlacesShots|ChannelsDiscovery|EmojiShots|GroupAdminDirectory|GroupCallShots|MessageSelectionForward|SettingsProfileAndPrivacy|SidebarShots)$'

copy_test_shot() {
    cp "$work/$1.png" "$work/screens/$2.png"
}

copy_test_shot m3-emoji-search-light emoji
copy_test_shot m2-final-mention-popup-dark mentions
copy_test_shot forward/multi-select selection
copy_test_shot forward/recipients forwarding
copy_test_shot m4-attach-image-light attachment
copy_test_shot group/permissions permissions
copy_test_shot group/admins admins
copy_test_shot channels/owner-profile channel-info
copy_test_shot place-2-history-dark-1280x800-100 calls
copy_test_shot place-4-dial-number-light-1280x800-100 dialler
copy_test_shot win-d1-picker-dark-1280 group-call-picker
copy_test_shot win-g10-four-dark-1280 group-video
copy_test_shot settings/edit-profile-light profile
copy_test_shot settings/privacy-dark privacy

# Leave the published set alone if a demo or screenshot test failed.
cp "$work/screens/"*.png .github/screenshots/
