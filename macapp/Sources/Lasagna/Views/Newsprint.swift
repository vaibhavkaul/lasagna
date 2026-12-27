import SwiftUI

/// One repeatable two-scale ink screen. Draw it once at Retina resolution,
/// then tile it behind controls without doing any work on chat updates.
struct Newsprint: View {
    var body: some View {
        Image(decorative: Self.tile, scale: 2)
            .resizable(resizingMode: .tile)
            .allowsHitTesting(false)
            .accessibilityHidden(true)
    }

    private static let tile: CGImage = {
        let size = 320
        var pixels = [UInt8](repeating: 0, count: size * size * 4)
        var seed: UInt32 = 873
        func random() -> Double {
            seed = seed &* 1664525 &+ 1013904223
            return Double(seed) / 4294967296
        }
        for y in 0..<size {
            for x in 0..<size {
                // Stagger five-point dots and vary their radius in diagonal bands.
                let dx = Double((x + (y / 10 % 2) * 5) % 10) - 4.5
                let dy = Double(y % 10) - 4.5
                let wave = sin(Double(x + 2 * y) * 2 * .pi / Double(size))
                let edge = 2.2 + wave + random() * 0.7 - hypot(dx, dy)
                let fleck = random()
                let light = fleck < 0.029
                let strength = light ? 0.42 : fleck > 0.986 ? 0.55 : min(1, max(0, edge)) * 0.28
                let alpha = UInt8(strength * 255)
                let i = (y * size + x) * 4
                if light {
                    pixels[i] = alpha
                    pixels[i + 1] = alpha
                    pixels[i + 2] = alpha
                }
                pixels[i + 3] = alpha
            }
        }
        return CGImage(width: size, height: size, bitsPerComponent: 8, bitsPerPixel: 32,
                       bytesPerRow: size * 4, space: CGColorSpaceCreateDeviceRGB(),
                       bitmapInfo: CGBitmapInfo(rawValue: CGImageAlphaInfo.premultipliedLast.rawValue),
                       provider: CGDataProvider(data: Data(pixels) as CFData)!, decode: nil,
                       shouldInterpolate: true, intent: .defaultIntent)!
    }()
}
