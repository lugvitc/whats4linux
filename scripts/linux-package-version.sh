# Native package version and revision, without Fedora's distribution suffix.
# Keep the original BUILD_VERSION for the app, tray and non-Linux artifacts.
linux_package_version() {
  local format=$1 version=$2 variant=$3
  local base=${version%%-*} suffix=${version#*-}

  # All three package managers sort 0nightly.DATE before 0.0.0 and later tags.
  if [[ $variant == nightly ]]; then
    printf '0nightly.%s-1\n' "$version"
  elif [[ $version != *-* ]]; then
    printf '%s-1\n' "$version"
  else
    case "$format" in
      deb)  printf '%s~%s-1\n' "$base" "$suffix" ;;
      rpm)  printf '%s-0.%s\n' "$base" "${suffix//-/.}" ;;
      arch) printf '%spre.%s-1\n' "$base" "${suffix//-/.}" ;;
      *) return 2 ;;
    esac
  fi
}
