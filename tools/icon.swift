// Draws the app icon: swift tools/icon.swift resources/icon.png
import AppKit
let size = 1024.0
let rep = NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: 1024, pixelsHigh: 1024, bitsPerSample: 8, samplesPerPixel: 4,
                           hasAlpha: true, isPlanar: false, colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0)!
NSGraphicsContext.saveGraphicsState()
NSGraphicsContext.current = NSGraphicsContext(bitmapImageRep: rep)
let body = NSRect(x: 100, y: 100, width: size - 200, height: size - 200)
NSGradient(starting: NSColor(srgbRed: 0.93, green: 0.55, blue: 0.40, alpha: 1),
           ending: NSColor(srgbRed: 0.76, green: 0.33, blue: 0.22, alpha: 1))!
    .draw(in: NSBezierPath(roundedRect: body, xRadius: 186, yRadius: 186), angle: -90)
let config = NSImage.SymbolConfiguration(pointSize: 430, weight: .medium)
    .applying(.init(paletteColors: [.white]))
let symbol = NSImage(systemSymbolName: "square.stack.3d.up.fill", accessibilityDescription: nil)!
    .withSymbolConfiguration(config)!
symbol.draw(in: NSRect(x: (size - symbol.size.width) / 2, y: (size - symbol.size.height) / 2,
                       width: symbol.size.width, height: symbol.size.height))
NSGraphicsContext.restoreGraphicsState()
try rep.representation(using: .png, properties: [:])!.write(to: URL(fileURLWithPath: CommandLine.arguments[1]))
