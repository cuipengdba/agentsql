// Render the application's vector mark from mobile/icon.xml at Xcode's required sizes.
import CoreGraphics
import Foundation
import ImageIO

enum RenderError: Error { case invalidSize, bitmap, png }
struct Catalog: Decodable {
    struct Icon: Decodable { let size: String; let scale: String; let filename: String? }
    let images: [Icon]
}
let folder = URL(fileURLWithPath: CommandLine.arguments[1])
let catalog = try JSONDecoder().decode(Catalog.self, from: Data(contentsOf: folder.appendingPathComponent("Contents.json")))
for entry in catalog.images {
    guard let file = entry.filename else { continue }
    guard let points = Double(entry.size.split(separator: "x").first ?? ""),
          let scale = Double(entry.scale.dropLast()),
          (1...1024).contains(points * scale) else { throw RenderError.invalidSize }
    let size = points * scale
    let pixels = Int(size.rounded())
    // 8-bit RGB needs a fourth (ignored) byte for a drawable context.
    guard let ctx = CGContext(data: nil, width: pixels, height: pixels,
        bitsPerComponent: 8, bytesPerRow: pixels * 4,
        space: CGColorSpaceCreateDeviceRGB(), bitmapInfo: CGImageAlphaInfo.noneSkipLast.rawValue)
    else { throw RenderError.bitmap }
    ctx.scaleBy(x: CGFloat(size / 108), y: CGFloat(size / 108))
    ctx.translateBy(x: 0, y: 108)
    ctx.scaleBy(x: 1, y: -1)
    ctx.setFillColor(red: 16/255, green: 45/255, blue: 68/255, alpha: 1)
    ctx.fill(CGRect(x: 0, y: 0, width: 108, height: 108))
    ctx.setFillColor(red: 25/255, green: 186/255, blue: 167/255, alpha: 1)
    ctx.move(to: CGPoint(x: 54, y: 16))
    ctx.addLine(to: CGPoint(x: 85, y: 28))
    ctx.addLine(to: CGPoint(x: 85, y: 52))
    ctx.addQuadCurve(to: CGPoint(x: 54, y: 92), control: CGPoint(x: 85, y: 76))
    ctx.addQuadCurve(to: CGPoint(x: 23, y: 52), control: CGPoint(x: 23, y: 76))
    ctx.addLine(to: CGPoint(x: 23, y: 28))
    ctx.closePath()
    ctx.fillPath()
    ctx.setStrokeColor(gray: 1, alpha: 1)
    ctx.setLineWidth(4)
    ctx.strokeEllipse(in: CGRect(x: 38, y: 35, width: 32, height: 12))
    for y in [52.0, 63.0] {
        let bottom = CGFloat(y)
        ctx.move(to: CGPoint(x: 38, y: 41))
        ctx.addLine(to: CGPoint(x: 38, y: bottom))
        ctx.addCurve(to: CGPoint(x: 70, y: bottom), control1: CGPoint(x: 38, y: bottom+8), control2: CGPoint(x: 70, y: bottom+8))
        ctx.addLine(to: CGPoint(x: 70, y: 41))
        ctx.strokePath()
    }
    let url = folder.appendingPathComponent(file) as CFURL
    guard let image = ctx.makeImage(),
          let dst = CGImageDestinationCreateWithURL(url, "public.png" as CFString, 1, nil)
    else { throw RenderError.png }
    CGImageDestinationAddImage(dst, image, nil)
    guard CGImageDestinationFinalize(dst) else { throw RenderError.png }
}
