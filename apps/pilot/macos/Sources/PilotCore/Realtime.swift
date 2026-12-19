import Foundation

public enum Service: String, Codable, CaseIterable, Sendable {
    case qwen = "Qwen Omni Realtime"
    case openAI = "OpenAI Realtime"
    case gemini = "Gemini Live"

    public var model: String {
        switch self {
        case .qwen: "qwen3.8-omni-flash-realtime"
        case .openAI: "gpt-realtime-2.1"
        case .gemini: "gemini-4-live"
        }
    }
}

public struct Profile: Codable, Equatable, Sendable {
    public var service: Service = .qwen
    public var model = Service.qwen.model
    /// Optional for Qwen: empty uses the region's shared endpoint.
    public var workspace = ""
    public var region = "cn-beijing"
    public init() {}

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        service = try c.decodeIfPresent(Service.self, forKey: .service) ?? .qwen
        model = try c.decodeIfPresent(String.self, forKey: .model) ?? service.model
        workspace = try c.decodeIfPresent(String.self, forKey: .workspace) ?? ""
        region = try c.decodeIfPresent(String.self, forKey: .region) ?? "cn-beijing"
    }

    public var validModelID: Bool {
        model.range(of: #"^[A-Za-z0-9][a-zA-Z0-9_.-]{0,119}$"#, options: .regularExpression) != nil
    }

    public var endpoint: URL? {
        guard validModelID else { return nil }
        switch service {
        case .qwen:
            guard ["cn-beijing", "ap-southeast-1"].contains(region) else { return nil }
            if workspace.isEmpty {
                let host = region == "cn-beijing" ? "dashscope.aliyuncs.com" : "dashscope-intl.aliyuncs.com"
                return URL(string: "wss://\(host)/api-ws/v1/realtime?model=\(model)")
            }
            guard workspace.range(of: #"^[a-z0-9][a-z0-9-]{0,62}$"#, options: .regularExpression) != nil else { return nil }
            return URL(string: "wss://\(workspace).\(region).maas.aliyuncs.com/api-ws/v1/realtime?model=\(model)")
        case .openAI: return URL(string: "wss://api.openai.com/v1/realtime?model=\(model)")
        case .gemini: return URL(string: "wss://generativelanguage.googleapis.com/ws/google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent")
        }
    }
}

public typealias Object = [String: Any]

public struct Call {
    public let id: String
    public let name: String
    public let arguments: Object
    public init(id: String, name: String, arguments: Object) {
        self.id = id
        self.name = name
        self.arguments = arguments
    }
}

public enum Event {
    case ready, end, interrupted
    case failed(code: String? = nil, message: String? = nil)
    case text(String), transcript(String), audio(Data), tools([Call])
}

public struct Wire {
    let profile: Profile
    public init(_ profile: Profile) { self.profile = profile }
    var gemini: Bool { profile.service == .gemini }
    public var rate: Double { profile.service == .openAI ? 24000 : 16000 }

    public func setup(instructions: String, functions: [Object]) -> Object {
        if gemini {
            var setup: Object = [
                "model": "models/" + profile.model,
                "generationConfig": ["responseModalities": ["AUDIO"]],
                "systemInstruction": ["parts": [["text": instructions]]],
                "inputAudioTranscription": Object(), "outputAudioTranscription": Object(),
                "realtimeInputConfig": ["automaticActivityDetection": ["disabled": true]]
            ]
            if !functions.isEmpty {
                let blocking = functions.map { $0.merging(["behavior": "BLOCKING"]) { old, _ in old } }
                setup["tools"] = [["functionDeclarations": blocking]]
            }
            return ["setup": setup]
        }
        var session: Object = [
            "instructions": instructions,
            "tools": functions.map { $0.merging(["type": "function"]) { old, _ in old } }
        ]
        if profile.service == .qwen {
            session["modalities"] = ["text"]
            session["turn_detection"] = NSNull()
            session["input_audio_format"] = "pcm"
        } else {
            session["type"] = "realtime"
            session["output_modalities"] = ["text"]
            session["audio"] = ["input": ["turn_detection": NSNull()]]
        }
        return ["type": "session.update", "session": session]
    }

    public func text(_ value: String) -> [Object] { turn(text: value) }
    public func audio(_ data: Data) -> [Object] { turn(audio: data) }

    /// 100 ms of silence. Qwen binds image buffers to an audio commit and needs audio before any image.
    static let silence = Data(count: 3200)

    private func audioChunks(_ data: Data) -> [Object] {
        stride(from: 0, to: data.count, by: 3200).map { start in
            let bytes = data[start..<min(start + 3200, data.count)].base64EncodedString()
            return gemini ? ["realtimeInput": ["audio": ["mimeType": "audio/pcm;rate=16000", "data": bytes]]]
                          : ["type": "input_audio_buffer.append", "audio": bytes]
        }
    }

    /// Streams a screen frame into the live session without asking for a response.
    /// Qwen requires audio in the buffer before appending an image after a commit.
    public func frame(_ jpeg: Data) -> [Object] {
        let data = jpeg.base64EncodedString()
        switch profile.service {
        case .qwen: return audioChunks(Self.silence) + [["type": "input_image_buffer.append", "image": data]]
        case .gemini: return [["realtimeInput": ["video": ["mimeType": "image/jpeg", "data": data]]]]
        case .openAI:
            return [["type": "conversation.item.create", "item": ["type": "message", "role": "user",
                     "content": [["type": "input_image", "image_url": "data:image/jpeg;base64," + data]]] as Object]]
        }
    }

    /// One user turn: optional speech, the latest frame and text, then a response request.
    public func turn(text: String? = nil, audio: Data? = nil, frame jpeg: Data? = nil) -> [Object] {
        var parts: [Object] = []
        if let text { parts.append(["type": "input_text", "text": text]) }
        switch profile.service {
        case .gemini:
            var events: [Object] = [["realtimeInput": ["activityStart": Object()]]]
            if let audio { events += audioChunks(audio) }
            if let jpeg { events += frame(jpeg) }
            if let text { events.append(["realtimeInput": ["text": text]]) }
            events.append(["realtimeInput": ["activityEnd": Object()]])
            return events
        case .qwen:
            var events = audioChunks(audio ?? (jpeg == nil ? Data() : Self.silence))
            if let jpeg { events.append(["type": "input_image_buffer.append", "image": jpeg.base64EncodedString()]) }
            if !parts.isEmpty { events.append(["type": "conversation.item.create", "item": ["type": "message", "role": "user", "content": parts] as Object]) }
            if audio != nil || jpeg != nil { events.append(["type": "input_audio_buffer.commit"]) }
            events.append(["type": "response.create"])
            return events
        case .openAI:
            var events: [Object] = []
            if let audio { events += audioChunks(audio) + [["type": "input_audio_buffer.commit"]] }
            if let jpeg { parts.append(["type": "input_image", "image_url": "data:image/jpeg;base64," + jpeg.base64EncodedString()]) }
            if !parts.isEmpty { events.append(["type": "conversation.item.create", "item": ["type": "message", "role": "user", "content": parts] as Object]) }
            events.append(["type": "response.create"])
            return events
        }
    }

    /// Tool outputs, plus the screen after the actions, then the next response request.
    /// For Qwen, commit the audio/image buffer before function_call_output to avoid its 8-item turn queue overflow.
    public func results(_ calls: [(Call, String)], frame jpeg: Data? = nil, audio: Data? = nil) -> [Object] {
        if gemini {
            let results: [Object] = calls.map { call, result in
                ["id":call.id,"name":call.name,"response":["result":result]]
            }
            var events: [Object] = []
            if let jpeg { events += frame(jpeg) }
            events.append(["toolResponse": ["functionResponses": results]])
            if let audio { events += turn(audio: audio) }
            return events
        }
        let outputs: [Object] = calls.map { call, result in
            ["type":"conversation.item.create","item":["type":"function_call_output","call_id":call.id,"output":result]]
        }
        if profile.service == .qwen {
            var events = audioChunks(audio ?? (jpeg == nil ? Data() : Self.silence))
            if let jpeg { events.append(["type": "input_image_buffer.append", "image": jpeg.base64EncodedString()]) }
            if audio != nil || jpeg != nil { events.append(["type": "input_audio_buffer.commit"]) }
            return events + outputs + [["type": "response.create"]]
        }
        return outputs + turn(audio: audio, frame: jpeg)
    }

    private static func errorEvent(_ packet: Object) -> Event {
        guard let err = packet["error"] as? Object else { return .failed() }
        let code = err["code"] as? String ?? err["type"] as? String
        let message = (err["message"] as? String).map { String($0.prefix(300)) }
        return .failed(code: code, message: message)
    }

    public func decode(_ packet: Object) -> [Event] {
        if packet["error"] != nil { return [Self.errorEvent(packet)] }
        if gemini {
            if packet["setupComplete"] != nil { return [.ready] }
            if packet["goAway"] != nil || packet["toolCallCancellation"] != nil { return [.interrupted] }
            if let tool = packet["toolCall"] as? Object {
                guard let calls = tool["functionCalls"] as? [Object] else { return [.failed()] }
                return [parse(calls)]
            }
            guard let body = packet["serverContent"] as? Object else { return [] }
            if body["interrupted"] as? Bool == true { return [.interrupted] }
            var events: [Event] = []
            if let transcript = (body["outputTranscription"] as? Object)?["text"] as? String { events.append(.transcript(transcript)) }
            if let parts = (body["modelTurn"] as? Object)?["parts"] as? [Object] {
                for part in parts where part["thought"] as? Bool != true {
                    if let text = part["text"] as? String { events.append(.text(text)) }
                    if let audio = part["inlineData"] as? Object, let base64 = audio["data"] as? String,
                       let bytes = Data(base64Encoded: base64) { events.append(.audio(bytes)) }
                }
            }
            if body["turnComplete"] as? Bool == true { events.append(.end) }
            return events
        }
        switch packet["type"] as? String {
        case "session.updated": return [.ready]
        case "response.text.delta", "response.output_text.delta":
            guard let text = packet["delta"] as? String else { return [.failed()] }
            return [.text(text)]
        case "response.done":
            guard let response = packet["response"] as? Object,
                  response["status"] as? String == "completed",
                  let output = response["output"] as? [Object] else { return [.failed()] }
            let calls = output.filter { $0["type"] as? String == "function_call" }
            return calls.isEmpty ? [.end] : [parse(calls)]
        case "error": return [Self.errorEvent(packet)]
        default: return []
        }
    }

    private func parse(_ items: [Object]) -> Event {
        guard (1...8).contains(items.count) else { return .failed() }
        var ids = Set<String>()
        var calls: [Call] = []
        for item in items {
            guard let name = item["name"] as? String, let id = item[gemini ? "id" : "call_id"] as? String,
                  !id.isEmpty, id.utf8.count <= 256, ids.insert(id).inserted else { return .failed() }
            var args = item["args"] as? Object
            if !gemini {
                guard let json = item["arguments"] as? String, json.utf8.count < 8192 else { return .failed() }
                args = (try? JSONSerialization.jsonObject(with: Data(json.utf8))) as? Object
            }
            guard let args else { return .failed() }
            calls.append(Call(id: id, name: name, arguments: args))
        }
        return .tools(calls)
    }
}
