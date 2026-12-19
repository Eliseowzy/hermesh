import Foundation
import Testing
import PilotCore

@Test func profileRejectsEndpointInjection() {
    #expect(Service.openAI.model == "gpt-realtime-2.1")
    #expect(Service.gemini.model == "gemini-4-live")
    var profile = Profile()
    #expect(profile.endpoint?.absoluteString == "wss://dashscope.aliyuncs.com/api-ws/v1/realtime?model=qwen3.8-omni-flash-realtime")
    profile.region = "ap-southeast-1"
    #expect(profile.endpoint?.host == "dashscope-intl.aliyuncs.com")
    profile.region = "cn-beijing"
    profile.workspace = "ws-example"
    #expect(profile.endpoint?.host == "ws-example.cn-beijing.maas.aliyuncs.com")
    profile.workspace = "ws?redirect=host"
    #expect(profile.endpoint == nil)
    profile.service = .openAI
    profile.model = "x&param=y"
    #expect(profile.endpoint == nil)
}

@Test func providerFrames() throws {
    for service in Service.allCases {
        var profile = Profile()
        profile.service = service
        profile.model = service.model
        let wire = Wire(profile)
        let frames = wire.audio(Data(repeating:1,count:7200))
        let setup = wire.setup(instructions:"test",functions:[])
        #expect(JSONSerialization.isValidJSONObject(frames))
        #expect(JSONSerialization.isValidJSONObject(setup))
        if service == .gemini {
            #expect(setup["setup"] != nil)
            #expect(frames.allSatisfy { $0["realtimeInput"] != nil })
            if case .interrupted = wire.decode(["toolCallCancellation": ["ids":["id"]]]).first {} else { Issue.record("missing cancellation") }
        } else {
            let types = frames.compactMap { $0["type"] as? String }
            #expect(types.last == "response.create")
            #expect(types.filter { $0 == "input_audio_buffer.commit" }.count == 1)
            #expect(!types.contains("input_image_buffer.append"))
        }
    }
}

@Test func toolCorrelationAndIncompleteCalls() {
    let wire = Wire(Profile())
    let item = ["type":"function_call","call_id":"id","name":"scroll","arguments":"{}"]
    func event(_ items: [Object]) -> Event? {
        wire.decode(["type":"response.done","response":["status":"completed","output":items] as Object]).first
    }
    #expect(wire.decode(["type":"response.function_call_arguments.delta","delta":"{"]).isEmpty)
    guard case .tools(let calls) = event([item]) else { Issue.record("missing call"); return }
    let messages = wire.results([(calls[0],"ok")])
    #expect((messages[0]["item"] as? Object)?["call_id"] as? String == "id")
    #expect(messages.count == 2)
    guard case .failed = event([item,item]) else { Issue.record("duplicate accepted"); return }
    var broken = item
    broken["arguments"] = "{"
    guard case .failed = event([broken]) else { Issue.record("incomplete JSON accepted"); return }
}

@Test func geminiCorrelatesToolWithoutResponseCreate() {
    var profile = Profile()
    profile.service = .gemini
    let wire = Wire(profile)
    let setup = wire.setup(instructions: "test", functions: [["name": "open_app", "description": "open"]])
    let tools = ((setup["setup"] as? Object)?["tools"] as? [Object])?.first?["functionDeclarations"] as? [Object]
    #expect(tools?.first?["behavior"] as? String == "BLOCKING")

    let call: Object = ["id":"test","name":"point","args":["ref":"c2"]]
    let events = wire.decode(["toolCall":["functionCalls":[call]]])
    guard case .tools(let calls) = events.first else { Issue.record("missing call"); return }
    let replies = wire.results([(calls[0],"ok")])
    #expect(replies.count == 1)
    let results = (replies[0]["toolResponse"] as? Object)?["functionResponses"] as? [Object]
    #expect(results?.first?["id"] as? String == "test")

    let withFrame = wire.results([(calls[0], "ok")], frame: Data([255, 216, 255]))
    #expect(withFrame.count == 2)
    #expect((withFrame[0]["realtimeInput"] as? Object)?["video"] != nil)
    #expect(withFrame[1]["toolResponse"] != nil)
    #expect(!withFrame.contains { ($0["realtimeInput"] as? Object)?["activityStart"] != nil })
}

@Test func savedProfileDecodesWithMissingFields() throws {
    let old = #"{"service":"Qwen Omni Realtime","workspace":"ws-example","operatorModel":"qwen3-vl-plus"}"#
    let profile = try JSONDecoder().decode(Profile.self, from: Data(old.utf8))
    #expect(profile.workspace == "ws-example")
    #expect(profile.model == Service.qwen.model)
    #expect(profile.region == "cn-beijing")
}

@Test func serverErrorPreservesCodeAndMessage() {
    let wire = Wire(Profile())
    let event = wire.decode(["type": "error", "error": ["code": "data_inspection_failed", "message": "blocked"] as Object]).first
    guard case .failed(let code, let message) = event else { Issue.record("expected failed"); return }
    #expect(code == "data_inspection_failed")
    #expect(message == "blocked")
}
