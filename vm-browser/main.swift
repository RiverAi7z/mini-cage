// Browser prototype: one macOS window showing Chromium inside a Linux VM.
//   CageBrowser --data DIR [--scale 1|2]
//   CageBrowser --data DIR --install      (headless first-time setup)
import AppKit
import Virtualization

var dataDir = ""
var install = false
var forcedScale: Int?
var argv = Array(CommandLine.arguments.dropFirst())
while !argv.isEmpty {
    switch argv.removeFirst() {
    case "--data": dataDir = argv.removeFirst()
    case "--install": install = true
    case "--scale": forcedScale = Int(argv.removeFirst())
    default: break
    }
}
let root = URL(fileURLWithPath: dataDir)
func path(_ name: String) -> URL { root.appendingPathComponent(name) }

// Two processes writing one disk image would corrupt it.
let lockFD = open(path("lock").path, O_CREAT | O_RDWR, 0o600)
if lockFD < 0 || flock(lockFD, LOCK_EX | LOCK_NB) != 0 {
    FileHandle.standardError.write("this environment is already running\n".data(using: .utf8)!)
    exit(1)
}

// The proxy macOS is set to use; the guest is relayed to it over vsock.
func systemProxy() -> (host: String, port: String)? {
    guard let d = CFNetworkCopySystemProxySettings()?.takeRetainedValue() as? [String: Any],
          (d["HTTPSEnable"] as? Int) == 1,
          let host = d["HTTPSProxy"] as? String, let port = d["HTTPSPort"] as? Int else { return nil }
    return (host, String(port))
}
let relayPort: UInt32 = 3128

func tcpDial(_ host: String, _ port: String) -> Int32 {
    var hints = addrinfo()
    hints.ai_socktype = SOCK_STREAM
    var res: UnsafeMutablePointer<addrinfo>?
    guard getaddrinfo(host, port, &hints, &res) == 0, let r = res else { return -1 }
    defer { freeaddrinfo(res) }
    let fd = socket(r.pointee.ai_family, r.pointee.ai_socktype, r.pointee.ai_protocol)
    if fd >= 0 && connect(fd, r.pointee.ai_addr, r.pointee.ai_addrlen) != 0 { close(fd); return -1 }
    return fd
}

func pump(_ from: Int32, _ to: Int32) {
    var buf = [UInt8](repeating: 0, count: 65536)
    loop: while true {
        let n = read(from, &buf, buf.count)
        if n <= 0 { break }
        var off = 0
        while off < n {
            let w = buf.withUnsafeBytes { write(to, $0.baseAddress! + off, n - off) }
            if w <= 0 { break loop }
            off += w
        }
    }
    shutdown(to, SHUT_WR)
}

// The only way out of the guest: every vsock connection goes to the one proxy.
final class Relay: NSObject, VZVirtioSocketListenerDelegate {
    let host: String, port: String
    init(host: String, port: String) { self.host = host; self.port = port }
    func listener(_ listener: VZVirtioSocketListener, shouldAcceptNewConnection c: VZVirtioSocketConnection,
                  from device: VZVirtioSocketDevice) -> Bool {
        let tcp = tcpDial(host, port)
        if tcp < 0 { return false }
        let guest = c.fileDescriptor
        let group = DispatchGroup()
        for (a, b) in [(guest, tcp), (tcp, guest)] {
            group.enter()
            Thread.detachNewThread { pump(a, b); group.leave() }
        }
        group.notify(queue: .main) { close(tcp); c.close() }
        return true
    }
}

func makeConfiguration(width: Int, height: Int, network: Bool) throws -> VZVirtualMachineConfiguration {
    let cfg = VZVirtualMachineConfiguration()
    cfg.platform = VZGenericPlatformConfiguration()
    cfg.cpuCount = 4
    cfg.memorySize = 4 << 30

    let boot = VZEFIBootLoader()
    let efi = path("efi.vars")
    boot.variableStore = FileManager.default.fileExists(atPath: efi.path)
        ? VZEFIVariableStore(url: efi)
        : try VZEFIVariableStore(creatingVariableStoreAt: efi)
    cfg.bootLoader = boot

    func disk(_ url: URL, _ readOnly: Bool) throws -> VZStorageDeviceConfiguration {
        VZVirtioBlockDeviceConfiguration(attachment: try VZDiskImageStorageDeviceAttachment(url: url, readOnly: readOnly))
    }
    cfg.storageDevices = [try disk(path("disk.raw"), false)]
    if install { cfg.storageDevices.append(try disk(path("seed.iso"), true)) }

    // The guest network config is keyed to the MAC address, so keep it stable.
    let macFile = path("mac")
    let mac: VZMACAddress
    if let s = try? String(contentsOf: macFile, encoding: .utf8), let m = VZMACAddress(string: s) {
        mac = m
    } else {
        mac = VZMACAddress.randomLocallyAdministered()
        try mac.string.write(to: macFile, atomically: true, encoding: .utf8)
    }
    let net = VZVirtioNetworkDeviceConfiguration()
    net.attachment = VZNATNetworkDeviceAttachment()
    net.macAddress = mac
    if network { cfg.networkDevices = [net] }
    cfg.socketDevices = [VZVirtioSocketDeviceConfiguration()]

    let gpu = VZVirtioGraphicsDeviceConfiguration()
    gpu.scanouts = [VZVirtioGraphicsScanoutConfiguration(widthInPixels: width, heightInPixels: height)]
    cfg.graphicsDevices = [gpu]
    cfg.keyboards = [VZUSBKeyboardConfiguration()]
    cfg.pointingDevices = [VZUSBScreenCoordinatePointingDeviceConfiguration()]
    cfg.entropyDevices = [VZVirtioEntropyDeviceConfiguration()]

    // Clipboard shared through spice-vdagent in the guest.
    let console = VZVirtioConsoleDeviceConfiguration()
    let port = VZVirtioConsolePortConfiguration()
    port.name = VZSpiceAgentPortAttachment.spiceAgentPortName
    let spice = VZSpiceAgentPortAttachment()
    spice.sharesClipboard = true
    port.attachment = spice
    console.ports[0] = port
    cfg.consoleDevices = [console]

    cfg.directorySharingDevices = ["ctl", "share"].map { tag in
        let fs = VZVirtioFileSystemDeviceConfiguration(tag: tag)
        fs.share = VZSingleDirectoryShare(directory: VZSharedDirectory(url: path(tag), readOnly: false))
        return fs
    }
    try cfg.validate()
    return cfg
}

if install {
    final class Headless: NSObject, VZVirtualMachineDelegate {
        func guestDidStop(_ vm: VZVirtualMachine) { exit(0) }
        func virtualMachine(_ vm: VZVirtualMachine, didStopWithError error: Error) { print(error); exit(1) }
    }
    let vm = VZVirtualMachine(configuration: try makeConfiguration(width: 1280, height: 800, network: true))
    let delegate = Headless()
    vm.delegate = delegate
    vm.start { if case .failure(let e) = $0 { print(e); exit(1) } }
    dispatchMain()
}

// Without this the guest scrolls the opposite way to macOS.
final class GuestView: VZVirtualMachineView {
    override func scrollWheel(with event: NSEvent) {
        guard let source = event.cgEvent, let flipped = source.copy() else { return super.scrollWheel(with: event) }
        // Line deltas first: setting them rewrites the other two.
        for field: CGEventField in [.scrollWheelEventDeltaAxis1, .scrollWheelEventDeltaAxis2,
                                    .scrollWheelEventPointDeltaAxis1, .scrollWheelEventPointDeltaAxis2] {
            flipped.setIntegerValueField(field, value: -source.getIntegerValueField(field))
        }
        for field: CGEventField in [.scrollWheelEventFixedPtDeltaAxis1, .scrollWheelEventFixedPtDeltaAxis2] {
            flipped.setDoubleValueField(field, value: -source.getDoubleValueField(field))
        }
        super.scrollWheel(with: NSEvent(cgEvent: flipped) ?? event)
    }
}

final class App: NSObject, NSApplicationDelegate, NSWindowDelegate, VZVirtualMachineDelegate {
    var window: NSWindow!
    let view = GuestView()
    let cover = NSTextField(labelWithString: "正在启动…")
    var coverBox = NSView()
    var vm: VZVirtualMachine!
    var scale = 2
    var stopping = false
    var pendingResize: DispatchWorkItem?
    var relay: Relay?
    let listener = VZVirtioSocketListener()

    func pixels() -> (Int, Int) {
        let size = scale == 1 ? view.bounds.size : view.convertToBacking(view.bounds).size
        return (max(800, Int(size.width)), max(600, Int(size.height)))
    }

    func applicationDidFinishLaunching(_ notification: Notification) {
        window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 1200, height: 800),
                          styleMask: [.titled, .closable, .miniaturizable, .resizable],
                          backing: .buffered, defer: false)
        window.title = "Cage 浏览器（样机）"
        window.minSize = NSSize(width: 800, height: 600)
        window.collectionBehavior = [.fullScreenPrimary]
        window.delegate = self
        window.center()

        let content = NSView(frame: window.contentLayoutRect)
        view.frame = content.bounds
        view.automaticallyReconfiguresDisplay = false
        content.addSubview(view)

        // Hides the Linux boot text until the browser is up.
        coverBox = NSView(frame: content.bounds)
        coverBox.wantsLayer = true
        coverBox.layer?.backgroundColor = NSColor.windowBackgroundColor.cgColor
        cover.translatesAutoresizingMaskIntoConstraints = false
        coverBox.addSubview(cover)
        cover.centerXAnchor.constraint(equalTo: coverBox.centerXAnchor).isActive = true
        cover.centerYAnchor.constraint(equalTo: coverBox.centerYAnchor).isActive = true
        content.addSubview(coverBox)
        window.contentView = content
        // Constraints, not autoresizing masks: the VM view ignores the latter and kept its first size.
        for child in [view, coverBox] {
            child.translatesAutoresizingMaskIntoConstraints = false
            NSLayoutConstraint.activate([
                child.leadingAnchor.constraint(equalTo: content.leadingAnchor),
                child.trailingAnchor.constraint(equalTo: content.trailingAnchor),
                child.topAnchor.constraint(equalTo: content.topAnchor),
                child.bottomAnchor.constraint(equalTo: content.bottomAnchor),
            ])
        }
        window.makeKeyAndOrderFront(nil)
        NSApp.activate(ignoringOtherApps: true)

        scale = forcedScale ?? min(2, max(1, Int(window.backingScaleFactor)))
        try? FileManager.default.removeItem(at: path("ctl/ready"))
        try? "\(scale)".write(to: path("ctl/scale"), atomically: true, encoding: .utf8)
        try? FileManager.default.removeItem(at: path("ctl/region"))

        guard let proxy = systemProxy() else {
            cover.stringValue = "没有检测到系统 HTTPS 代理。请在 Surge/Clash 里开启“设置为系统代理”后重开。"
            return
        }
        relay = Relay(host: proxy.host, port: proxy.port)
        listener.delegate = relay
        window.title = "Cage 浏览器（样机）· 代理 \(proxy.host):\(proxy.port)"
        do {
            let (w, h) = pixels()
            vm = VZVirtualMachine(configuration: try makeConfiguration(width: w, height: h, network: false))
        } catch {
            cover.stringValue = "无法创建虚拟机：\(error.localizedDescription)"
            return
        }
        vm.delegate = self
        (vm.socketDevices.first as? VZVirtioSocketDevice)?.setSocketListener(listener, forPort: relayPort)
        view.virtualMachine = vm
        vm.start { [weak self] result in
            if case .failure(let e) = result { self?.cover.stringValue = "启动失败：\(e.localizedDescription)" }
        }

        Timer.scheduledTimer(withTimeInterval: 0.5, repeats: true) { [weak self] timer in
            guard let self, FileManager.default.fileExists(atPath: path("ctl/ready").path) else { return }
            timer.invalidate()
            self.coverBox.isHidden = true
            if let region = try? String(contentsOf: path("ctl/region"), encoding: .utf8) {
                self.window.title += " · " + region.trimmingCharacters(in: .whitespacesAndNewlines)
            }
            self.resizeGuest()
            self.window.makeFirstResponder(self.view)
        }
    }

    func note(_ text: String) {
        let file = path("host.log")
        if !FileManager.default.fileExists(atPath: file.path) { FileManager.default.createFile(atPath: file.path, contents: nil) }
        guard let h = try? FileHandle(forWritingTo: file) else { return }
        _ = try? h.seekToEnd()
        try? h.write(contentsOf: "\(Date()) \(text)\n".data(using: .utf8)!)
        try? h.close()
    }
    func resizeGuest() {
        let displays = vm?.graphicsDevices.first?.displays ?? []
        let (w, h) = pixels()
        note("resize: window \(window.contentLayoutRect.size), view \(view.bounds.size) -> \(w)x\(h), displays \(displays.map { $0.sizeInPixels })")
        guard let display = displays.first else { return }
        do {
            try display.reconfigure(configuration: VZVirtioGraphicsScanoutConfiguration(widthInPixels: w, heightInPixels: h))
            note("reconfigure accepted, display now \(display.sizeInPixels)")
        } catch { note("reconfigure failed: \(error)") }
    }
    func scheduleResize() {
        pendingResize?.cancel()
        let work = DispatchWorkItem { [weak self] in self?.resizeGuest() }
        pendingResize = work
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.25, execute: work)
    }
    func windowDidResize(_ notification: Notification) { scheduleResize() }
    func windowDidChangeBackingProperties(_ notification: Notification) { scheduleResize() }

    // Closing the window shuts the guest down cleanly before the process exits.
    func shutdown() {
        guard let vm, vm.state == .running, !stopping else { exit(0) }
        stopping = true
        cover.stringValue = "正在关机…"
        coverBox.isHidden = false
        try? vm.requestStop()
        DispatchQueue.main.asyncAfter(deadline: .now() + 15) { exit(0) }
    }
    func windowShouldClose(_ sender: NSWindow) -> Bool { shutdown(); return false }
    func applicationShouldTerminate(_ sender: NSApplication) -> NSApplication.TerminateReply {
        shutdown()
        return .terminateCancel
    }
    func guestDidStop(_ vm: VZVirtualMachine) { exit(0) }
    func virtualMachine(_ vm: VZVirtualMachine, didStopWithError error: Error) {
        cover.stringValue = "虚拟机异常停止：\(error.localizedDescription)"
        coverBox.isHidden = false
    }
}

signal(SIGPIPE, SIG_IGN)
let app = NSApplication.shared
let delegate = App()
app.delegate = delegate
app.setActivationPolicy(.regular)
// Only ⌘Q belongs to macOS; every other shortcut goes to the guest.
let bar = NSMenu()
let item = NSMenuItem()
item.submenu = NSMenu()
item.submenu!.addItem(withTitle: "关闭环境", action: #selector(NSApplication.terminate(_:)), keyEquivalent: "q")
bar.addItem(item)
app.mainMenu = bar
// Test hook: `kill -USR1` changes the window size, to check the guest follows.
signal(SIGUSR1, SIG_IGN)
let resizeTest = DispatchSource.makeSignalSource(signal: SIGUSR1, queue: .main)
resizeTest.setEventHandler {
    let w = delegate.window!
    w.setContentSize(w.contentLayoutRect.width == 1000 ? NSSize(width: 1200, height: 800) : NSSize(width: 1000, height: 700)) }
resizeTest.resume()
app.run()
