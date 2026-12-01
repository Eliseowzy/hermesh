import HermeshKit
import Testing

@Test func hostedCenterIsTheConsoleOrigin() {
    #expect(hostedCenter(consoleURL: "https://hermesh.io/overview")?.absoluteString == "https://hermesh.io")
    #expect(hostedCenter(consoleURL: "https://hermesh.io/overview?code=fixture#old")?.absoluteString == "https://hermesh.io")
    #expect(hostedCenter(consoleURL: "https://127.0.0.1:8443/overview/")?.absoluteString == "https://127.0.0.1:8443")
    #expect(hostedCenter(consoleURL: "https://hermesh.io")?.absoluteString == "https://hermesh.io")
    for console in ["", "/overview", "hermesh.io/overview"] {
        #expect(hostedCenter(consoleURL: console) == nil, "\(console)")
    }
}
