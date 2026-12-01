// swift-tools-version: 5.9
import PackageDescription

let package = Package(
    name: "SimulatorProbe",
    platforms: [.iOS(.v16)],
    products: [.library(name: "SimulatorProbe", targets: ["SimulatorProbe"])],
    targets: [
        .target(name: "SimulatorProbe"),
        .testTarget(name: "SimulatorProbeTests", dependencies: ["SimulatorProbe"])
    ]
)
