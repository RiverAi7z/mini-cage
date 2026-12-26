// The window of one environment: a Linux VM with no network card, whose only
// way out is vsock to the proxy given by --relay. (Installing the system, with
// no user in it yet, has a card as well.)
//   CageVM --dir DIR --name NAME --relay HOST:PORT
//   CageVM --dir DIR --install --seed ISO [--relay HOST:PORT]   (headless)
//   CageVM --dir DIR --headless   (runs until the guest powers off, cut off)
import AppKit
import Virtualization

var dirPath = "", envName = "Cage", relayAddress = "", seedPath = "", sharePath = ""
var install = false, headless = false
var english = false
var appearance = ""
// The machine's size; the system is installed with the usual one.
var cpus = 4, memoryGB = 4
// Heard later; until then the signal must not end the process.
signal(SIGUSR1, SIG_IGN)
signal(SIGUSR2, SIG_IGN)
var argv = Array(CommandLine.arguments.dropFirst())
while !argv.isEmpty {
    switch argv.removeFirst() {
    case "--dir": dirPath = argv.removeFirst()
    case "--name": envName = argv.removeFirst()
    case "--relay": relayAddress = argv.removeFirst()
    case "--seed": seedPath = argv.removeFirst()
    case "--share": sharePath = argv.removeFirst()
    case "--lang": english = argv.removeFirst() == "en"
    case "--appearance": appearance = argv.removeFirst()
    case "--cpus": cpus = Int(argv.removeFirst()) ?? cpus
    case "--memory": memoryGB = Int(argv.removeFirst()) ?? memoryGB
    case "--install": install = true
    case "--headless": headless = true
    default: break
    }
}
let root = URL(fileURLWithPath: dirPath)
func path(_ name: String) -> URL { root.appendingPathComponent(name) }

// Two processes writing one disk image would corrupt it.
let lockFD = open(path("vm.lock").path, O_CREAT | O_RDWR, 0o600)
if lockFD < 0 || flock(lockFD, LOCK_EX | LOCK_NB) != 0 {
    FileHandle.standardError.write("disk in use\n".data(using: .utf8)!)
    exit(1)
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
    init(_ address: String) {
        let cut = address.lastIndex(of: ":")!
        host = String(address[..<cut]).trimmingCharacters(in: CharacterSet(charactersIn: "[]"))
        port = String(address[address.index(after: cut)...])
    }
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

func makeConfiguration(width: Int, height: Int) throws -> VZVirtualMachineConfiguration {
    let cfg = VZVirtualMachineConfiguration()
    cfg.platform = VZGenericPlatformConfiguration()
    cfg.cpuCount = min(max(cpus, VZVirtualMachineConfiguration.minimumAllowedCPUCount),
                       VZVirtualMachineConfiguration.maximumAllowedCPUCount)
    cfg.memorySize = min(max(UInt64(memoryGB) << 30, VZVirtualMachineConfiguration.minimumAllowedMemorySize),
                         VZVirtualMachineConfiguration.maximumAllowedMemorySize)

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
    if install { cfg.storageDevices.append(try disk(URL(fileURLWithPath: seedPath), true)) }

    // A card only while the system is installed: without one the fresh image
    // waits two minutes for a network before it does anything. Downloads still
    // go through --relay when there is one. Environments never have a card.
    if install {
        let net = VZVirtioNetworkDeviceConfiguration()
        net.attachment = VZNATNetworkDeviceAttachment()
        cfg.networkDevices = [net]
    }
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
        let folder = tag == "share" && !sharePath.isEmpty ? URL(fileURLWithPath: sharePath) : path(tag)
        fs.share = VZSingleDirectoryShare(directory: VZSharedDirectory(url: folder, readOnly: false))
        return fs
    }
    try cfg.validate()
    return cfg
}

let relay: Relay? = relayAddress.isEmpty ? nil : Relay(relayAddress)
let listener = VZVirtioSocketListener()
listener.delegate = relay

func attachRelay(_ vm: VZVirtualMachine) {
    if relay != nil { (vm.socketDevices.first as? VZVirtioSocketDevice)?.setSocketListener(listener, forPort: relayPort) }
}

signal(SIGPIPE, SIG_IGN)

// Runs a handler on the main queue when the signal arrives.
var signalSources: [DispatchSourceSignal] = []
func on(_ number: Int32, _ handler: @escaping () -> Void) {
    signal(number, SIG_IGN)
    let source = DispatchSource.makeSignalSource(signal: number, queue: .main)
    source.setEventHandler(handler: handler)
    source.resume()
    signalSources.append(source)
}

if install || headless {
    final class Headless: NSObject, VZVirtualMachineDelegate {
        func guestDidStop(_ vm: VZVirtualMachine) { exit(0) }
        func virtualMachine(_ vm: VZVirtualMachine, didStopWithError error: Error) { print(error); exit(1) }
    }
    let vm = VZVirtualMachine(configuration: try makeConfiguration(width: 1280, height: 800))
    let delegate = Headless()
    vm.delegate = delegate
    attachRelay(vm)
    on(SIGTERM) { exit(1) } // what is not finished is thrown away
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

func flag(_ country: String) -> String {
    let letters = country.unicodeScalars.filter { ("A"..."Z").contains($0) }
    if letters.count != 2 { return "" }
    return String(String.UnicodeScalarView(letters.compactMap { UnicodeScalar(0x1F1E6 + $0.value - 65) }))
}

// The manager's colors (theme.go).
func rgb(_ hex: Int, _ alpha: CGFloat = 1) -> NSColor {
    NSColor(srgbRed: CGFloat(hex >> 16 & 255) / 255, green: CGFloat(hex >> 8 & 255) / 255,
            blue: CGFloat(hex & 255) / 255, alpha: alpha)
}
func themed(light: NSColor, dark: NSColor) -> NSColor {
    NSColor(name: nil) { $0.bestMatch(from: [.aqua, .darkAqua]) == .darkAqua ? dark : light }
}

// A progress bar in the app's terracotta: AppKit's comes only in the system's accent.
final class Bar: NSView {
    private let fill = CALayer()
    var percent = 0.0 { didSet { needsDisplay = true } }
    // Something is going on whose end cannot be told: a piece slides along.
    var waiting = false { didSet { needsDisplay = true } }

    override init(frame: NSRect) {
        super.init(frame: frame)
        wantsLayer = true
        layer?.masksToBounds = true
        layer?.cornerRadius = 3
        fill.cornerRadius = 3
        layer?.addSublayer(fill)
    }
    required init?(coder: NSCoder) { fatalError() }
    override var wantsUpdateLayer: Bool { true }
    override func updateLayer() {
        layer?.backgroundColor = themed(light: rgb(0x1f1e1d, 0.1), dark: rgb(0xdedcd1, 0.14)).cgColor
        CATransaction.begin()
        CATransaction.setDisableActions(true)
        fill.backgroundColor = rgb(0xc6613f).cgColor
        let share = waiting ? 0.3 : min(max(percent, 0), 100) / 100
        fill.frame = CGRect(x: 0, y: 0, width: bounds.width * share, height: bounds.height)
        CATransaction.commit()
        fill.removeAnimation(forKey: "slide")
        if waiting {
            let slide = CABasicAnimation(keyPath: "position.x")
            slide.fromValue = -fill.frame.width / 2
            slide.toValue = bounds.width + fill.frame.width / 2
            slide.duration = 1.2
            slide.repeatCount = .infinity
            fill.add(slide, forKey: "slide")
        }
    }
}

final class Cover: NSView {
    override var wantsUpdateLayer: Bool { true }
    override func updateLayer() {
        layer?.backgroundColor = themed(light: rgb(0xfaf9f5), dark: rgb(0x262624)).cgColor
    }
}

// Over the frozen screen of a paused environment: why, and the way back.
final class Hold: NSView {
    let title = NSTextField(labelWithString: "")
    let button = NSButton(title: "", target: nil, action: nil)
    override init(frame: NSRect) {
        super.init(frame: frame)
        wantsLayer = true
        title.font = .systemFont(ofSize: 15, weight: .medium)
        button.bezelStyle = .rounded
        button.bezelColor = rgb(0xc6613f)
        button.controlSize = .large
        for child in [title, button] {
            child.translatesAutoresizingMaskIntoConstraints = false
            addSubview(child)
            child.centerXAnchor.constraint(equalTo: centerXAnchor).isActive = true
        }
        title.centerYAnchor.constraint(equalTo: centerYAnchor, constant: -18).isActive = true
        button.topAnchor.constraint(equalTo: title.bottomAnchor, constant: 16).isActive = true
    }
    required init?(coder: NSCoder) { fatalError() }
    override var wantsUpdateLayer: Bool { true }
    override func updateLayer() {
        layer?.backgroundColor = themed(light: rgb(0xfaf9f5, 0.96), dark: rgb(0x262624, 0.96)).cgColor
    }
    // Clicks do not reach the guest underneath.
    override func mouseDown(with event: NSEvent) {}

    func show(_ why: String) {
        let parts = why.split(separator: " ").map(String.init)
        switch parts.first {
        case "checking": title.stringValue = english ? "Checking the network…" : "正在检查网络…"
        case "offline-again": title.stringValue = english ? "Still cannot reach the proxy" : "仍然连不上代理"
        case "moved" where parts.count == 3:
            title.stringValue = (english ? "Paused: exit country changed " : "已暂停：出口国家变了 ") + parts[1] + " → " + parts[2]
        default: title.stringValue = english ? "Network lost, environment paused" : "网络已断开，环境已暂停"
        }
        button.title = english ? "Resume" : "恢复"
        button.isEnabled = why != "checking"
    }
}

final class App: NSObject, NSApplicationDelegate, NSWindowDelegate, VZVirtualMachineDelegate {
    let hold = Hold()
    var window: NSWindow!
    let view = GuestView()
    let cover = Cover()
    let bar = Bar()
    // In a desktop environment: Claude, or the browser it signs in with.
    var switcher: NSSegmentedControl?
    var showing = ""
    let caption = NSTextField(labelWithString: "")
    var vm: VZVirtualMachine!
    var stopping = false
    var pendingResize: DispatchWorkItem?

    func pixels() -> (Int, Int) {
        let size = view.convertToBacking(view.bounds).size
        return (max(800, Int(size.width)), max(600, Int(size.height)))
    }

    func addSwitcher() {
        let type = (try? String(contentsOf: path("ctl/type"), encoding: .utf8)) ?? ""
        if type.trimmingCharacters(in: .whitespacesAndNewlines) != "desktop" { return }
        let control = NSSegmentedControl(labels: ["Claude", english ? "Browser" : "浏览器"],
                                         trackingMode: .selectOne, target: self, action: #selector(choose(_:)))
        for (i, name) in ["sparkles", "globe"].enumerated() {
            control.setImage(NSImage(systemSymbolName: name, accessibilityDescription: nil), forSegment: i)
            control.setImageScaling(.scaleProportionallyDown, forSegment: i)
        }
        control.selectedSegment = 0
        control.selectedSegmentBezelColor = rgb(0xc6613f)
        control.isEnabled = false
        control.sizeToFit()
        let holder = NSView(frame: NSRect(x: 0, y: 0, width: control.frame.width + 8, height: 28))
        control.setFrameOrigin(NSPoint(x: 0, y: (28 - control.frame.height) / 2))
        holder.addSubview(control)
        let accessory = NSTitlebarAccessoryViewController()
        accessory.view = holder
        accessory.layoutAttribute = .right
        window.addTitlebarAccessoryViewController(accessory)
        switcher = control

        // Follow the guest when it changes by itself, as when Claude opens a link.
        Timer.scheduledTimer(withTimeInterval: 0.5, repeats: true) { [weak self] _ in
            guard let self else { return }
            let now = (try? String(contentsOf: path("ctl/front"), encoding: .utf8)) ?? ""
            if now != showing {
                showing = now
                switcher?.selectedSegment = now == "browser" ? 1 : 0
            }
        }
    }

    // Locks the screen while the file "hold" is there; the engine has cut the
    // network. The machine is paused too, unless it is from a system that
    // could not set its clock right again.
    func apply() {
        guard let vm, !stopping else { return }
        if let why = try? String(contentsOf: path("hold"), encoding: .utf8) {
            hold.show(why)
            hold.isHidden = false
            switcher?.isEnabled = false
            window.makeFirstResponder(nil)
            if vm.canPause && FileManager.default.fileExists(atPath: path("ctl/freezes").path) {
                vm.pause { [weak self] _ in self?.apply() }
            }
        } else {
            if !hold.isHidden {
                hold.isHidden = true
                switcher?.isEnabled = cover.isHidden
                window.makeFirstResponder(view)
            }
            if vm.canResume { vm.resume { [weak self] _ in self?.apply() } }
        }
    }

    @objc func goOn() {
        hold.button.isEnabled = false
        // The engine checks the way out, and says in "hold" what it found.
        if getppid() > 1 { kill(getppid(), SIGUSR1) }
    }

    @objc func choose(_ sender: NSSegmentedControl) {
        try? (sender.selectedSegment == 1 ? "browser" : "claude").write(to: path("ctl/show"), atomically: true, encoding: .utf8)
        window.makeFirstResponder(view)
    }

    func applicationDidFinishLaunching(_ notification: Notification) {
        window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 1200, height: 800),
                          styleMask: [.titled, .closable, .miniaturizable, .resizable],
                          backing: .buffered, defer: false)
        window.title = envName
        window.minSize = NSSize(width: 800, height: 600)
        window.collectionBehavior = [.fullScreenPrimary]
        window.delegate = self
        window.center()
        window.setFrameAutosaveName("env-" + root.lastPathComponent)

        let content = NSView(frame: window.contentLayoutRect)
        view.automaticallyReconfiguresDisplay = false
        content.addSubview(view)
        // Hides the Linux boot text until the app is up.
        cover.wantsLayer = true
        bar.translatesAutoresizingMaskIntoConstraints = false
        cover.addSubview(bar)
        caption.textColor = .secondaryLabelColor
        caption.translatesAutoresizingMaskIntoConstraints = false
        cover.addSubview(caption)
        content.addSubview(cover)
        hold.button.target = self
        hold.button.action = #selector(goOn)
        hold.isHidden = true
        content.addSubview(hold)
        window.contentView = content
        addSwitcher()
        // Constraints, not autoresizing masks: the VM view ignores the latter.
        for child in [view, cover, hold] {
            child.translatesAutoresizingMaskIntoConstraints = false
            NSLayoutConstraint.activate([
                child.leadingAnchor.constraint(equalTo: content.leadingAnchor),
                child.trailingAnchor.constraint(equalTo: content.trailingAnchor),
                child.topAnchor.constraint(equalTo: content.topAnchor),
                child.bottomAnchor.constraint(equalTo: content.bottomAnchor),
            ])
        }
        bar.centerXAnchor.constraint(equalTo: cover.centerXAnchor).isActive = true
        bar.centerYAnchor.constraint(equalTo: cover.centerYAnchor).isActive = true
        bar.widthAnchor.constraint(equalToConstant: 260).isActive = true
        bar.heightAnchor.constraint(equalToConstant: 6).isActive = true
        caption.centerXAnchor.constraint(equalTo: cover.centerXAnchor).isActive = true
        caption.topAnchor.constraint(equalTo: bar.bottomAnchor, constant: 12).isActive = true
        // A test run stays behind whatever is being worked in.
        if ProcessInfo.processInfo.environment["CAGE_DEBUG"] != nil {
            window.orderBack(nil)
        } else {
            window.makeKeyAndOrderFront(nil)
            NSApp.activate(ignoringOtherApps: true)
        }

        let scale = min(2, max(1, Int(window.backingScaleFactor)))
        try? FileManager.default.removeItem(at: path("ctl/region"))
        try? "\(scale)".write(to: path("ctl/scale"), atomically: true, encoding: .utf8)

        do {
            let (w, h) = pixels()
            vm = VZVirtualMachine(configuration: try makeConfiguration(width: w, height: h))
        } catch {
            FileHandle.standardError.write("\(error)\n".data(using: .utf8)!)
            exit(1)
        }
        vm.delegate = self
        attachRelay(vm)
        view.virtualMachine = vm
        vm.start { [weak self] result in
            if case .failure(let e) = result {
                FileHandle.standardError.write("\(e)\n".data(using: .utf8)!)
                exit(1)
            }
            self?.apply()
        }

        Timer.scheduledTimer(withTimeInterval: 0.5, repeats: true) { [weak self] timer in
            guard let self else { return }
            // What a slow start is busy with.
            let stage = (try? String(contentsOf: path("ctl/stage"), encoding: .utf8))?
                .trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            switch stage {
            case "install": caption.stringValue = english ? "Installing Claude Desktop" : "正在安装 Claude 桌面版"
            case "update": caption.stringValue = english ? "Checking for updates" : "正在检查更新"
            case "upgrade": caption.stringValue = english ? "Upgrading the system" : "正在升级系统"
            case "failed": caption.stringValue = english ? "Install failed, retrying" : "安装失败，正在重试"
            default: caption.stringValue = english ? "Starting" : "启动中"
            }
            if let text = try? String(contentsOf: path("ctl/percent"), encoding: .utf8),
               let percent = Double(text.trimmingCharacters(in: .whitespacesAndNewlines)) {
                bar.percent = percent
            }
            guard FileManager.default.fileExists(atPath: path("ctl/ready").path) else { return }
            timer.invalidate()
            self.cover.isHidden = true
            self.switcher?.isEnabled = self.hold.isHidden
            if let region = try? String(contentsOf: path("ctl/region"), encoding: .utf8) {
                let mark = flag(String(region.prefix(2)))
                if !mark.isEmpty { self.window.title = mark + " " + envName }
            }
            self.resizeGuest()
            self.window.makeFirstResponder(self.view)
        }
    }

    func resizeGuest() {
        guard let display = vm?.graphicsDevices.first?.displays.first else { return }
        let (w, h) = pixels()
        try? display.reconfigure(configuration: VZVirtioGraphicsScanoutConfiguration(widthInPixels: w, heightInPixels: h))
    }
    func scheduleResize() {
        pendingResize?.cancel()
        let work = DispatchWorkItem { [weak self] in self?.resizeGuest() }
        pendingResize = work
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.25, execute: work)
    }
    func windowDidResize(_ notification: Notification) { scheduleResize() }
    func windowDidChangeBackingProperties(_ notification: Notification) { scheduleResize() }

    // Asked for from the manager, which is the app in front: the window comes
    // to the top even when macOS will not hand over the keyboard with it.
    func front() {
        window?.deminiaturize(nil)
        window?.makeKeyAndOrderFront(nil)
        window?.orderFrontRegardless()
        NSApp.activate(ignoringOtherApps: true)
    }

    // Closing the window shuts the guest down cleanly before the process exits.
    func shutdown() {
        // A paused guest has to run to shut down; it stays cut off.
        if let vm, vm.state == .paused, !stopping {
            vm.resume { [weak self] _ in self?.shutdown() }
            return
        }
        guard let vm, vm.state == .running, !stopping else {
            if !stopping { exit(0) }
            return
        }
        stopping = true
        cover.isHidden = false
        caption.stringValue = english ? "Shutting down" : "正在关闭"
        bar.waiting = true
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
        FileHandle.standardError.write("\(error)\n".data(using: .utf8)!)
        exit(1)
    }
}

let app = NSApplication.shared
let delegate = App()
app.delegate = delegate
// No Dock icon of its own: Cage has the one, however many environments run.
app.setActivationPolicy(.accessory)
if appearance == "light" { app.appearance = NSAppearance(named: .aqua) }
if appearance == "dark" { app.appearance = NSAppearance(named: .darkAqua) }
on(SIGTERM) { delegate.shutdown() }
on(SIGUSR1) { delegate.apply() }
on(SIGUSR2) { delegate.front() }
// Only ⌘Q belongs to macOS; every other shortcut goes to the guest.
let bar = NSMenu()
let item = NSMenuItem()
item.submenu = NSMenu()
item.submenu!.addItem(withTitle: english ? "Close Environment" : "关闭环境", action: #selector(NSApplication.terminate(_:)), keyEquivalent: "q")
bar.addItem(item)
app.mainMenu = bar
app.run()
