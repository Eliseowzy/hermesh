import { create } from "@bufbuild/protobuf";
import { MachineSchema, ProjectSchema } from "@hermesh/proto/local";
import { describe, expect, test } from "vitest";
import { groupBranches, groupDefaultMembers, groupsWith, isProjectGroup, machineCan, memberProjectId, namesInAnyScript } from "./groups";

describe("project groups", () => {
  const shop = create(ProjectSchema, {
    machineId: "m1",
    projectId: "shop",
    members: [{ projectId: "shop-api" }, { projectId: "shop-web" }, { projectId: "shop-infra", offByDefault: true }],
  });
  const api = create(ProjectSchema, { machineId: "m1", projectId: "shop-api", repo: true });

  test("a group is a project with members", () => {
    expect(isProjectGroup(shop)).toBe(true);
    expect(isProjectGroup(api)).toBe(false);
    expect(isProjectGroup(undefined)).toBe(false);
  });

  test("new sessions leave out the members off by default", () => {
    expect(groupDefaultMembers(shop)).toEqual(["shop-api", "shop-web"]);
  });

  test("the groups a project is in, on its machine only", () => {
    const other = create(ProjectSchema, { machineId: "m2", projectId: "shop", members: [{ projectId: "shop-api" }] });
    expect(groupsWith([shop, api, other], "m1", "shop-api").map((g) => g.projectId)).toEqual(["shop"]);
    expect(groupsWith([shop, api], "m1", "shop")).toEqual([]);
  });

  test("a repository found in a root is named after the root and its folder", () => {
    expect(memberProjectId("/Users/me/code/shop", "/Users/me/code/shop/api", new Set(), true)).toBe("shop-api");
    expect(memberProjectId("/Users/me/code/shop", "/Users/me/code/shop/services/api", new Set(["shop-api"]), true)).toBe("shop-api-2");
    expect(memberProjectId("", "/Users/me/code/Web App", new Set(), true)).toBe("web-app");
    expect(memberProjectId("C:\\code\\shop", "C:\\code\\shop\\api", new Set(), true)).toBe("shop-api");
  });

  test("names in any script: not on a machine that says it is older; one whose status is not here is taken to be no older", () => {
    const m = (status?: { abilities: string[] }) => create(MachineSchema, { machineId: "m1", status });
    expect(namesInAnyScript(m({ abilities: ["project_groups", "unicode_project_names"] }))).toBe(true);
    expect(namesInAnyScript(m({ abilities: ["project_groups"] }))).toBe(false);
    expect(namesInAnyScript(m())).toBe(true);
  });

  test("branches: the ones every member has first, each with who has it", () => {
    const got = groupBranches([
      { projectId: "api", branches: ["main", "release/2", "hermesh/abc", "dev"] },
      { projectId: "web", branches: ["main", "dev", "dev"] },
    ]);
    expect(got).toEqual([
      { name: "dev", has: ["api", "web"] },
      { name: "main", has: ["api", "web"] },
      { name: "release/2", has: ["api"] },
    ]);
  });

  test("abilities come from the machine's status", () => {
    const m = create(MachineSchema, { machineId: "m1", status: { abilities: ["project_groups", "project_group_root"] } });
    expect(machineCan(m, "project_groups")).toBe(true);
    expect(machineCan(m, "project_group_subset")).toBe(false);
    expect(machineCan(undefined, "project_groups")).toBe(false);
  });
});
