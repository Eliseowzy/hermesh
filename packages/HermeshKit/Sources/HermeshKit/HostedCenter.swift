import Foundation

/// The hosted center a console page belongs to: the page's origin, where
/// /app-login and /.well-known/hermesh.json are (the console itself is a
/// page under it, e.g. https://hermesh.io/overview).
public func hostedCenter(consoleURL: String) -> URL? {
    guard var c = URLComponents(string: consoleURL), c.scheme != nil, let host = c.host, !host.isEmpty else { return nil }
    c.path = ""
    c.query = nil
    c.fragment = nil
    return c.url
}
