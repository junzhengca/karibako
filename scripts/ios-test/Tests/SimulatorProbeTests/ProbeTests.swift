import Foundation
import SimulatorProbe
import XCTest

final class ProbeTests: XCTestCase {
    func testPrivateSimulatorState() throws {
        #if targetEnvironment(simulator)
        let key = "KaribakoSimulatorProbe"
        let defaults = UserDefaults.standard
        XCTAssertNil(defaults.string(forKey: key))
        defaults.set(marker, forKey: key)
        XCTAssertEqual(defaults.string(forKey: key), marker)
        print("Simulator marker: \(marker)")
        #else
        XCTFail("The probe must run inside iOS Simulator")
        #endif
    }
}
