# Runs inside the VM as the X session. Edit, then reopen the window.
exec > /mnt/ctl/session.log 2>&1
set -x
SCALE=$(cat /mnt/ctl/scale 2>/dev/null || echo 2)
/usr/local/bin/cage-relay &
# Time zone and language follow the proxy exit. If the lookup fails, reuse the
# last answer; never fall back to the Mac's own settings.
GEO=$(python3 /mnt/ctl/region.py detect)
if [ -n "$GEO" ]; then echo "$GEO" > "$HOME/.cage-region"; else GEO=$(cat "$HOME/.cage-region" 2>/dev/null); fi
read -r COUNTRY ZONE LOCALE <<END
${GEO:-?? UTC en-US}
END
echo "$COUNTRY $ZONE $LOCALE" > /mnt/ctl/region
sudo /usr/bin/timedatectl set-timezone "$ZONE"
export TZ="$ZONE"
export LANG=en_US.UTF-8 LANGUAGE="$(echo "$LOCALE" | tr - _)"
export GTK_IM_MODULE=fcitx QT_IM_MODULE=fcitx XMODIFIERS=@im=fcitx
export XCURSOR_SIZE=$((24 * SCALE))
echo "Xft.dpi: $((96 * SCALE))" | xrdb -merge
setxkbmap -layout us -option altwin:ctrl_win
xset s off -dpms
openbox --config-file /etc/cage/openbox.xml &
spice-vdagent &
fcitx5 -d >/dev/null 2>&1
# Follow the macOS window size.
(stdbuf -oL udevadm monitor --udev --subsystem-match=drm | while read -r _; do
   OUT=$(xrandr | awk '/ connected/{print $1; exit}')
   xrandr --output "$OUT" --preferred
 done) &
# Debugging: a script dropped into the shared folder runs once, output beside it.
(while sleep 1; do
   [ -e /mnt/ctl/cmd ] && { sh /mnt/ctl/cmd > /mnt/ctl/cmd.out 2>&1; rm -f /mnt/ctl/cmd; }
   [ -e /mnt/ctl/shot ] && { scrot -o /mnt/ctl/screen.png; rm -f /mnt/ctl/shot; }
 done) &
(sleep 3; touch /mnt/ctl/ready) &
# Browser languages, and no window buttons.
python3 /mnt/ctl/region.py prefs "$HOME/.config/chromium" "$LOCALE"
# There is no taskbar, so bring back any window that gets minimized.
python3 - <<'PY' &
import ctypes as c, re, subprocess, time
x = c.CDLL('libX11.so.6')
x.XOpenDisplay.restype = c.c_void_p
d = c.c_void_p(x.XOpenDisplay(None))
def prop(*args):
    return subprocess.run(['xprop', *args], capture_output=True, text=True).stdout
while True:
    time.sleep(1)
    for w in re.findall(r'0x[0-9a-f]+', prop('-root', '_NET_CLIENT_LIST')):
        if 'Iconic' in prop('-id', w, 'WM_STATE'):
            x.XMapRaised(d, c.c_ulong(int(w, 16)))
            x.XFlush(d)
PY
until chromium --no-first-run --no-default-browser-check --password-store=basic \
    --proxy-server=http://127.0.0.1:3128 --disable-quic \
    --force-webrtc-ip-handling-policy=disable_non_proxied_udp \
    --start-maximized --force-device-scale-factor="$SCALE" https://claude.ai/login; do
  sleep 5
done
sudo /usr/sbin/poweroff
