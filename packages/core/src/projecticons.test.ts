import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { MachineSchema, ProjectSchema } from "@hermesh/proto/local";
import type { ProjectIconSchema } from "@hermesh/proto/machine";
import { describe, expect, test } from "vitest";
import { chosenOn, projectColor, projectIcon } from "./projecticons";

const machine = (machineId: string, o: { local?: boolean; online?: boolean } = {}) => create(MachineSchema, { machineId, machineName: machineId, online: true, ...o });
const app = (machineId: string, icon?: MessageInitShape<typeof ProjectIconSchema>) => create(ProjectSchema, { machineId, projectId: "app", icon });
const chosen = (ms: number) => ({ chosenAt: timestampFromMs(ms) });

describe("the icon of projects of one name", () => {
  const machines = [machine("a"), machine("b"), machine("me", { local: true })];

  test("this device's own machine's, else the first that has a picture", () => {
    expect(projectIcon("app", [app("a", { picture: "A" }), app("me", { picture: "M" })], machines)).toMatchObject({ machineId: "me", writeTo: "me" });
    expect(projectIcon("app", [app("b", { picture: "B" }), app("a", { picture: "A" })], machines)).toMatchObject({ machineId: "a", writeTo: "a" });
    expect(projectIcon("app", [app("a", { picture: "A" }), app("me", { color: 3 })], machines)).toMatchObject({ icon: { picture: "A" }, machineId: "a", writeTo: "me" });
    expect(projectIcon("app", [app("a", { color: 2 }), app("me", { color: 3 })], machines)).toMatchObject({ icon: { picture: "", color: 3 }, machineId: "me" });
  });

  test("what the owner chose last, on whichever machine", () => {
    const projects = [app("a", { color: 1, ...chosen(5) }), app("b", { color: 2, ...chosen(9) }), app("me", { picture: "M" })];
    expect(projectIcon("app", projects, machines)).toMatchObject({ icon: { color: 2 }, machineId: "b", writeTo: "me" });
    expect(chosenOn("app", projects, machines)).toEqual(["a", "b"]);
  });

  test("an offline machine's is shown, and cannot be changed", () => {
    const off = [machine("a", { online: false })];
    expect(projectIcon("app", [app("a", { picture: "A" })], off)).toMatchObject({ icon: { picture: "A" }, machineId: "a", writeTo: undefined, from: "a" });
    expect(chosenOn("app", [app("a", chosen(1))], off)).toEqual([]);
  });

  test("a machine from before icons: a colour by the name, which cannot be changed", () => {
    expect(projectIcon("app", [app("a")], machines)).toEqual({ icon: { picture: "", color: projectColor("app"), noLetter: false }, machineId: "", writeTo: undefined, from: undefined });
    // As the machine gives it first (internal/machine/project_icons.go).
    expect(["hermesh", "app", "笔记"].map(projectColor)).toEqual([1, 4, 4]);
  });
});
