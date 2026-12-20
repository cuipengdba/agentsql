import { describe, expect, it, vi } from "vitest";
import type { AdminView } from "@/api/types";
import { establishSession } from "./loginSession";

const session = { token: "synthetic-session", expires_at: "2099-01-01T00:00:00Z" };
const person: AdminView = { id: "1", username: "member", tenant_id: "ws", permissions: [], roles: [] };

describe("console session confirmation", () => {
  it("does not publish an unverified session", async () => {
    const save = vi.fn();
    const read = vi.fn(async () => { expect(save).not.toHaveBeenCalled(); return person; });
    expect(await establishSession(session, read, save)).toBeNull();
    expect(read).toHaveBeenCalledWith(session.token);
    expect(save).toHaveBeenCalledWith({ token: session.token, username: person.username, expiresAt: session.expires_at });
  });
  it("keeps invalid, pending MFA and expired responses off the profile endpoint", async () => {
    const save = vi.fn(), read = vi.fn();
    for (const data of [null, {}, { ...session, token: " " }, { ...session, expires_at: "invalid" },
      { ...session, mfa_required: true }]) {
      expect(await establishSession(data, read, save)).toBe("session");
    }
    expect(await establishSession({ ...session, expires_at: "2020-01-01T00:00:00Z" }, read, save)).toBe("expired");
    expect(read).not.toHaveBeenCalled();
    expect(save).not.toHaveBeenCalled();
  });
  it("requires identity even after MFA, and reports failed storage without leaking exceptions", async () => {
    const save = vi.fn();
    expect(await establishSession(session, async () => { throw Error("private"); }, save)).toBe("profile");
    expect(await establishSession(session, async () => ({ ...person, username: " " }), save)).toBe("profile");
    expect(save).not.toHaveBeenCalled();
    expect(await establishSession(session, async () => person, () => { throw Error("private"); })).toBe("storage");
  });
  it("rechecks expiry after a slow profile request", async () => {
    const save = vi.fn();
    const clock = vi.spyOn(Date, "now").mockReturnValueOnce(1).mockReturnValueOnce(Date.parse(session.expires_at));
    try {
      expect(await establishSession(session, async () => person, save)).toBe("expired");
      expect(save).not.toHaveBeenCalled();
    } finally { clock.mockRestore(); }
  });
});
