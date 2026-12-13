// swift-tools-version:5.9
// The Go wallet core as a local Swift package of the Runner project:
// Qwidmobile.xcframework beside this file is made by mobile/build/bind-ios.sh
// and is not in git (as Android's qwidmobile.aar is not). Until it exists
// Xcode cannot resolve this package.
import PackageDescription

let package = Package(
  name: "QwidCore",
  platforms: [.iOS(.v15)],
  products: [.library(name: "Qwidmobile", targets: ["Qwidmobile"])],
  targets: [.binaryTarget(name: "Qwidmobile", path: "Qwidmobile.xcframework")]
)
