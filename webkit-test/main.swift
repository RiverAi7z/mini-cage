// Login test only: a bare system WebKit browser to check whether claude.ai can be
// signed in to. Uses the system network settings and timezone.
import AppKit
import WebKit

let home = "https://claude.ai/login"
let storeID = UUID(uuidString: "7B0C1E52-7C0E-4A55-9E55-2F6B0A9C1D01")!

final class Browser: NSObject, WKNavigationDelegate, WKUIDelegate, NSWindowDelegate, NSTextFieldDelegate {
    static var open: [Browser] = []
    let window: NSWindow
    let web: WKWebView
    let address = NSTextField()
    var observers: [NSKeyValueObservation] = []

    init(configuration: WKWebViewConfiguration) {
        web = WKWebView(frame: .zero, configuration: configuration)
        window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 1200, height: 820),
                          styleMask: [.titled, .closable, .miniaturizable, .resizable],
                          backing: .buffered, defer: false)
        super.init()
        web.navigationDelegate = self
        web.uiDelegate = self
        web.isInspectable = true
        web.allowsBackForwardNavigationGestures = true

        func button(_ title: String, _ action: Selector) -> NSButton {
            let b = NSButton(title: title, target: self, action: action)
            b.setContentHuggingPriority(.required, for: .horizontal)
            return b
        }
        address.placeholderString = "输入或粘贴网址（邮件登录链接粘贴到这里后回车）"
        address.target = self
        address.action = #selector(go)
        address.cell?.sendsActionOnEndEditing = false
        address.cell?.usesSingleLineMode = true
        address.cell?.isScrollable = true

        let bar = NSStackView(views: [button("‹", #selector(back)), button("›", #selector(forward)),
                                      button("刷新", #selector(reload)), address,
                                      button("登录页", #selector(goHome))])
        bar.edgeInsets = NSEdgeInsets(top: 6, left: 8, bottom: 6, right: 8)
        let root = NSStackView(views: [bar, web])
        root.orientation = .vertical
        root.spacing = 0
        root.alignment = .width
        window.contentView = root
        window.isReleasedWhenClosed = false
        window.delegate = self
        window.title = "WebKit 登录测试"
        window.center()

        observers = [
            web.observe(\.url) { [weak self] w, _ in
                guard let self, self.address.currentEditor() == nil else { return }
                self.address.stringValue = w.url?.absoluteString ?? ""
            },
            web.observe(\.title) { [weak self] w, _ in
                if let t = w.title, !t.isEmpty { self?.window.title = t }
            },
        ]
        Browser.open.append(self)
        window.makeKeyAndOrderFront(nil)
    }

    func load(_ text: String) {
        var s = text.trimmingCharacters(in: .whitespacesAndNewlines)
        if !s.contains("://") { s = "https://" + s }
        if let u = URL(string: s) { web.load(URLRequest(url: u)) }
    }
    @objc func go() { load(address.stringValue); window.makeFirstResponder(web) }
    @objc func back() { web.goBack() }
    @objc func forward() { web.goForward() }
    @objc func reload() { web.reload() }
    @objc func goHome() { load(home) }
    func focusAddress() { window.makeFirstResponder(address) }

    func windowWillClose(_ notification: Notification) { Browser.open.removeAll { $0 === self } }

    func webView(_ webView: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!, withError error: Error) {
        window.title = "加载失败：\(error.localizedDescription)"
    }

    // OAuth sign-ins open a popup that must keep its link to the opener.
    func webView(_ webView: WKWebView, createWebViewWith configuration: WKWebViewConfiguration,
                 for navigationAction: WKNavigationAction, windowFeatures: WKWindowFeatures) -> WKWebView? {
        Browser(configuration: configuration).web
    }
    func webViewDidClose(_ webView: WKWebView) { window.close() }

    func webView(_ webView: WKWebView, runOpenPanelWith parameters: WKOpenPanelParameters,
                 initiatedByFrame frame: WKFrameInfo, completionHandler: @escaping ([URL]?) -> Void) {
        let panel = NSOpenPanel()
        panel.allowsMultipleSelection = parameters.allowsMultipleSelection
        panel.beginSheetModal(for: window) { completionHandler($0 == .OK ? panel.urls : nil) }
    }
    func webView(_ webView: WKWebView, runJavaScriptAlertPanelWithMessage message: String,
                 initiatedByFrame frame: WKFrameInfo, completionHandler: @escaping () -> Void) {
        let a = NSAlert(); a.messageText = message
        a.beginSheetModal(for: window) { _ in completionHandler() }
    }
    func webView(_ webView: WKWebView, runJavaScriptConfirmPanelWithMessage message: String,
                 initiatedByFrame frame: WKFrameInfo, completionHandler: @escaping (Bool) -> Void) {
        let a = NSAlert(); a.messageText = message
        a.addButton(withTitle: "确定"); a.addButton(withTitle: "取消")
        a.beginSheetModal(for: window) { completionHandler($0 == .alertFirstButtonReturn) }
    }
}

final class AppDelegate: NSObject, NSApplicationDelegate {
    let configuration: WKWebViewConfiguration = {
        let c = WKWebViewConfiguration()
        // Its own on-disk store, so nothing is shared with Safari.
        c.websiteDataStore = WKWebsiteDataStore(forIdentifier: storeID)
        // Without this the user agent lacks the Safari token and some sign-ins refuse it.
        c.applicationNameForUserAgent = "Version/27.3 Safari/605.1.15"
        return c
    }()

    var front: Browser? { Browser.open.first { $0.window.isKeyWindow } ?? Browser.open.last }

    func applicationDidFinishLaunching(_ notification: Notification) {
        Browser(configuration: configuration).load(home)
        NSApp.activate(ignoringOtherApps: true)
    }
    func applicationShouldTerminateAfterLastWindowClosed(_ sender: NSApplication) -> Bool { true }

    @objc func reload() { front?.reload() }
    @objc func focusAddress() { front?.focusAddress() }
    @objc func clearData() {
        configuration.websiteDataStore.removeData(ofTypes: WKWebsiteDataStore.allWebsiteDataTypes(),
                                                  modifiedSince: .distantPast) { [weak self] in
            self?.front?.goHome()
        }
    }
}

let app = NSApplication.shared
let delegate = AppDelegate()
app.delegate = delegate
app.setActivationPolicy(.regular)

// The Edit menu is what makes ⌘C / ⌘V work inside the page.
let bar = NSMenu()
func menu(_ title: String, _ items: [(String, Selector, String)]) {
    let m = NSMenu(title: title)
    for (t, a, k) in items { m.addItem(withTitle: t, action: a, keyEquivalent: k) }
    let holder = NSMenuItem()
    holder.submenu = m
    bar.addItem(holder)
}
menu("App", [("清除登录数据", #selector(AppDelegate.clearData), ""),
             ("退出", #selector(NSApplication.terminate(_:)), "q")])
menu("编辑", [("撤销", Selector(("undo:")), "z"), ("重做", Selector(("redo:")), "Z"),
            ("剪切", #selector(NSText.cut(_:)), "x"), ("复制", #selector(NSText.copy(_:)), "c"),
            ("粘贴", #selector(NSText.paste(_:)), "v"), ("全选", #selector(NSText.selectAll(_:)), "a")])
menu("显示", [("刷新", #selector(AppDelegate.reload), "r"), ("地址栏", #selector(AppDelegate.focusAddress), "l"),
            ("关闭窗口", #selector(NSWindow.performClose(_:)), "w")])
app.mainMenu = bar
app.run()
