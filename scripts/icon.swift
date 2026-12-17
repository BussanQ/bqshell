// Native build-time artwork for BQShell. The app contains no Swift runtime code.
import AppKit

let directory = URL(fileURLWithPath: CommandLine.arguments[1])
func rgb(_ color: UInt32) -> NSColor {
    NSColor(srgbRed: CGFloat((color >> 16) & 255) / 255,
            green: CGFloat((color >> 8) & 255) / 255, blue: CGFloat(color & 255) / 255, alpha: 1)
}
func draw(pixels: Int) -> Data {
    let bitmap = NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: pixels, pixelsHigh: pixels,
        bitsPerSample: 8, samplesPerPixel: 4, hasAlpha: true, isPlanar: false,
        colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0)!
    NSGraphicsContext.saveGraphicsState()
    defer { NSGraphicsContext.restoreGraphicsState() }
    let graphics = NSGraphicsContext(bitmapImageRep: bitmap)!
    NSGraphicsContext.current = graphics
    let g = graphics.cgContext
    let scale = CGFloat(pixels) / 1024
    g.scaleBy(x: scale, y: scale)
    let rect = NSRect(x: 96, y: 96, width: 832, height: 832)
    let plate = NSBezierPath(roundedRect: rect, xRadius: 184, yRadius: 184)
    g.saveGState()
    g.setShadow(offset: CGSize(width: 0, height: -12 * scale), blur: 20 * scale, color: NSColor.black.withAlphaComponent(0.30).cgColor)
    rgb(0x114897).setFill()
    plate.fill()
    g.restoreGState()
    NSGradient(colors: [rgb(0x379bff),rgb(0x2666dc),rgb(0x143f92)])!.draw(in: plate, angle: -70)
    NSColor.white.withAlphaComponent(0.34).setStroke()
    plate.lineWidth = 4
    plate.stroke()
    let terminal = NSBezierPath(roundedRect: NSRect(x: 194, y: 244, width: 636, height: 536), xRadius: 92, yRadius: 92)
    NSGradient(colors: [rgb(0x153961),rgb(0x0a1d3b)])!.draw(in: terminal, angle: -80)
    NSColor.white.withAlphaComponent(0.36).setStroke()
    terminal.lineWidth = 6
    terminal.stroke()
    let chevron = NSBezierPath()
    chevron.move(to: NSPoint(x: 324, y: 642))
    chevron.line(to: NSPoint(x: 466, y: 512))
    chevron.line(to: NSPoint(x: 324, y: 382))
    chevron.lineWidth = pixels > 32 ? 65 : 78
    chevron.lineCapStyle = .round
    chevron.lineJoinStyle = .round
    NSColor.white.setStroke()
    chevron.stroke()
    let cursor = NSBezierPath()
    cursor.move(to: NSPoint(x: 537, y: 382))
    cursor.line(to: NSPoint(x: 700, y: 382))
    cursor.lineWidth = chevron.lineWidth
    cursor.lineCapStyle = .round
    rgb(0x5af1ce).setStroke()
    cursor.stroke()
    return bitmap.representation(using: .png, properties: [:])!
}
for size in [16, 32, 128, 256, 512] {
    for scale in [1, 2] {
        let suffix = scale == 2 ? "@2x" : ""
        let url = directory.appendingPathComponent("icon_\(size)x\(size)\(suffix).png")
        try draw(pixels: size * scale).write(to: url)
    }
}
