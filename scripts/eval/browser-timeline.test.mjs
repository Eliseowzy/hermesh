import { test } from "node:test";
import assert from "node:assert/strict";
import { browserTimeline } from "./browser-timeline.mjs";

test("a browser timeline separates model, queue and approval and keeps only observation fields", async () => {
  const events = [
    {type:"message_completed",seq:1,message:{role:"assistant",duration_ms:43}},
    {type:"tool_started",seq:2,ts:100,call_id:"a",name:"call_tool",args:{name:"browser_batch"}},
    {type:"approval_requested",ts:102,call_id:"a"},
    {type:"approval_resolved",ts:202,call_id:"a"},
    {type:"tool_running",ts:207,call_id:"a"},
    {type:"tool_completed",result:{call_id:"a",details:{browser_steps:[
      {readiness:"pending",write:null,navigation_ms:15,first_content_ms:25,verification_ms:null,url:"private"},
      {readiness:"loaded",write:"response_received",navigation_ms:null,first_content_ms:null,verification_ms:10},
    ]}}},
  ];
  const timeline = await browserTimeline(events);
  assert.deepEqual(timeline, [{ name:"browser_batch", seq:2, modelSeq:1, modelMs:43, queueMs:7, approvalMs:100, uncertain:false,
    steps:[
      { readiness:"pending", write:null, navigationMs:15, firstContentMs:25, verificationMs:null },
      { readiness:"loaded", write:"response_received", navigationMs:null, firstContentMs:null, verificationMs:10 },
    ] }]);
});
