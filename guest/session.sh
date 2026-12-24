# Runs inside the VM as the X session. The host copies it in at every start.
exec > /mnt/ctl/session.log 2>&1
TYPE=$(cat /mnt/ctl/type 2>/dev/null || echo browser)
SCALE=$(cat /mnt/ctl/scale 2>/dev/null || echo 2)
# How far the start has got, for the host's progress bar.
step() { echo "$1" > /mnt/ctl/step; }
step session
# Only a system that catches up its clock afterwards may be frozen.
systemctl is-active -q cage-clock && touch /mnt/ctl/freezes
/usr/local/bin/cage-relay &
# Time zone and language follow the proxy exit. If the lookup fails, reuse the
# last answer; never fall back to the Mac's own settings.
GEO=$(python3 /mnt/ctl/region.py detect)
if [ -n "$GEO" ]; then echo "$GEO" > "$HOME/.cage-region"; else GEO=$(cat "$HOME/.cage-region" 2>/dev/null); fi
read -r COUNTRY ZONE LOCALE <<END
${GEO:-?? UTC en-US}
END
# A language chosen for the environment wins over the exit's.
CHOSEN=$(cat /mnt/ctl/locale 2>/dev/null)
[ -n "$CHOSEN" ] && LOCALE="$CHOSEN"
echo "$COUNTRY $ZONE $LOCALE" > /mnt/ctl/region
step region
sudo /usr/bin/timedatectl set-timezone "$ZONE"
export TZ="$ZONE"
export LANG=en_US.UTF-8 LANGUAGE="$(echo "$LOCALE" | tr - _)"
export http_proxy=http://127.0.0.1:3128 https_proxy=http://127.0.0.1:3128 no_proxy=localhost,127.0.0.1
export HTTP_PROXY="$http_proxy" HTTPS_PROXY="$https_proxy" NO_PROXY="$no_proxy"
export GTK_IM_MODULE=fcitx QT_IM_MODULE=fcitx XMODIFIERS=@im=fcitx
export XCURSOR_SIZE=$((24 * SCALE))
echo "Xft.dpi: $((96 * SCALE))" | xrdb -merge
setxkbmap -layout us -option altwin:ctrl_win
xset s off -dpms
# The working folder of the Mac, under its own name in the home folder.
for link in "$HOME"/*; do
  [ -L "$link" ] && [ "$(readlink "$link")" = /mnt/share ] && rm "$link"
done
NAME=$(cat /mnt/ctl/workdir 2>/dev/null)
if [ -n "$NAME" ]; then
  case "$NAME" in .*) NAME=workspace ;; esac
  [ -e "$HOME/$NAME" ] && NAME=workspace
  ln -sn /mnt/share "$HOME/$NAME"
fi
# The Mac's window already has buttons: apps that draw their own get none.
for v in 3.0 4.0; do
  mkdir -p "$HOME/.config/gtk-$v"
  printf '[Settings]\ngtk-decoration-layout=:\n' > "$HOME/.config/gtk-$v/settings.ini"
done
openbox --config-file /etc/cage/openbox.xml &
spice-vdagent &
fcitx5 -d >/dev/null 2>&1
# Follow the macOS window size.
(stdbuf -oL udevadm monitor --udev --subsystem-match=drm | while read -r _; do
   OUT=$(xrandr | awk '/ connected/{print $1; exit}')
   xrandr --output "$OUT" --preferred
 done) &
# Debugging hooks, only when the host asks for them.
if [ -e /mnt/ctl/debug ]; then
  (while sleep 1; do
     [ -e /mnt/ctl/cmd ] && { sh /mnt/ctl/cmd > /mnt/ctl/cmd.out 2>&1; rm -f /mnt/ctl/cmd; }
     [ -e /mnt/ctl/shot ] && { scrot -o /mnt/ctl/screen.png; rm -f /mnt/ctl/shot; }
   done) &
fi
# Browser languages, and no window buttons.
python3 /mnt/ctl/region.py prefs "$HOME/.config/chromium" "$LOCALE"
shown() { (sleep 3; touch /mnt/ctl/ready) & }

if [ "$TYPE" = desktop ]; then
  # The newest version, before it starts. The host says what is taking time, and
  # an installed one still opens when the update cannot be had.
  step desktop
  if command -v claude-desktop >/dev/null; then echo update; else echo install; fi > /mnt/ctl/stage
  until sudo /usr/local/sbin/cage-desktop || command -v claude-desktop >/dev/null; do
    echo failed > /mnt/ctl/stage
    sleep 15
    echo install > /mnt/ctl/stage
  done
  dpkg-query -W -f '${Version}' claude-desktop > /mnt/ctl/desktop-version
  rm -f /mnt/ctl/stage
  step app
  shown
  # The keyring holds the sign-in; the browser completes it.
  eval "$(gnome-keyring-daemon --start --components=secrets)"
  xdg-settings set default-web-browser chromium.desktop
  APP="claude-desktop --proxy-server=http://127.0.0.1:3128 --force-webrtc-ip-handling-policy=disable_non_proxied_udp --lang=$LOCALE"
  # Window keeping, and the switch to the browser and back in the host's title bar.
  SCALE="$SCALE" python3 /mnt/ctl/windows.py $APP &
  # A closed window leaves a blank screen: starting the app again reopens it.
  (sleep 40
   empty=0
   while sleep 2; do
     if xprop -root _NET_CLIENT_LIST | grep -q 0x; then empty=0; else empty=$((empty + 1)); fi
     [ $empty -ge 3 ] && { $APP & empty=0; sleep 10; }
   done) &
  until $APP; do sleep 5; done
  # Quit for good, not merely hidden.
  while pgrep -x claude-desktop >/dev/null; do sleep 5; done
else
  python3 /mnt/ctl/windows.py &
  step app
  shown
  until chromium --no-first-run --no-default-browser-check --password-store=basic \
      --start-maximized --force-device-scale-factor="$SCALE" https://claude.ai/login; do
    sleep 5
  done
fi
sudo /usr/sbin/poweroff
