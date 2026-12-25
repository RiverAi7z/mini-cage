# Runs inside the VM. There is no taskbar: this brings back minimized windows,
# shows what the host's title bar asks for, and tells it what is in front.
#   windows.py                       browser environment
#   windows.py CLAUDE-COMMAND...     desktop environment
import ctypes as c, os, re, subprocess, sys, time

x = c.CDLL('libX11.so.6')
x.XOpenDisplay.restype = c.c_void_p
x.XDefaultRootWindow.restype = c.c_ulong
x.XDefaultRootWindow.argtypes = [c.c_void_p]
x.XInternAtom.restype = c.c_ulong
x.XInternAtom.argtypes = [c.c_void_p, c.c_char_p, c.c_int]
display = c.c_void_p(x.XOpenDisplay(None))


class ClientMessage(c.Structure):
    _fields_ = [('type', c.c_int), ('serial', c.c_ulong), ('send_event', c.c_int), ('display', c.c_void_p),
                ('window', c.c_ulong), ('message_type', c.c_ulong), ('format', c.c_int),
                ('data', c.c_long * 5), ('pad', c.c_long * 12)]


def prop(*args):
    return subprocess.run(['xprop', *args], capture_output=True, text=True).stdout


def ids(name):
    return re.findall(r'0x[0-9a-f]+', prop('-root', name))


def kind(window):
    name = prop('-id', window, 'WM_CLASS').lower()
    return 'browser' if 'google-chrome' in name else 'claude' if 'claude' in name else ''


def activate(window):
    w = int(window, 16)
    event = ClientMessage(type=33, window=w, format=32,
                          message_type=x.XInternAtom(display, b'_NET_ACTIVE_WINDOW', 0))
    event.data[0] = 2  # asked for by a pager: the window manager obeys
    root = x.XDefaultRootWindow(display)
    x.XMapRaised(display, c.c_ulong(w))
    x.XSendEvent(display, c.c_ulong(root), 0, c.c_long(3 << 19), c.byref(event))
    x.XFlush(display)


def launch(command):
    subprocess.Popen(command, start_new_session=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)


def show(wanted):
    found = [w for w in ids('_NET_CLIENT_LIST_STACKING') if kind(w) == wanted]
    if found:
        for _ in range(5):
            activate(found[-1])
            time.sleep(0.2)
            if ids('_NET_ACTIVE_WINDOW')[:1] == found[-1:]:
                break
    elif wanted == 'browser':
        launch(['google-chrome-stable', '--no-first-run', '--no-default-browser-check', '--start-maximized',
                '--force-device-scale-factor=' + os.environ.get('SCALE', '2'), 'https://claude.ai/login'])
    elif sys.argv[1:]:
        launch(sys.argv[1:])


front, seen, ticks = '', '', 0
while True:
    time.sleep(0.3)
    try:
        with open('/mnt/ctl/show') as f:
            wanted = f.read().strip()
        os.remove('/mnt/ctl/show')
        if wanted in ('claude', 'browser'):
            show(wanted)
    except OSError:
        pass
    ticks += 1
    if ticks % 3:
        continue
    for w in ids('_NET_CLIENT_LIST'):
        if 'Iconic' in prop('-id', w, 'WM_STATE'):
            activate(w)
    active = ids('_NET_ACTIVE_WINDOW')
    if not active or active[0] == seen or not int(active[0], 16):
        continue
    now = kind(active[0])
    if now:
        seen = active[0]
        if now != front:
            front = now
            with open('/mnt/ctl/front', 'w') as f:
                f.write(front)
