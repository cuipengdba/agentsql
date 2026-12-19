import type { AdminView, LoginView } from "@/api/types";

export type LoginIssue = "credentials" | "challenge" | "session" | "expired" | "profile" | "storage";

interface Session {
  token: string;
  expiresAt: string;
  username: string;
}

export async function establishSession(
  data: LoginView | null, profile: (token: string) => Promise<AdminView>, save: (value: Session) => void,
): Promise<LoginIssue | null> {
  if (!data || data.mfa_required || typeof data.token !== "string" || !data.token.trim() ||
      typeof data.expires_at !== "string" || !Number.isFinite(Date.parse(data.expires_at))) return "session";
  const expiresAt = data.expires_at;
  if (Date.parse(expiresAt) <= Date.now()) return "expired";
  let username: string;
  try {
    const person = await profile(data.token);
    if (typeof person?.username !== "string" || !person.username.trim()) return "profile";
    username = person.username;
  } catch {
    return "profile";
  }
  if (Date.parse(expiresAt) <= Date.now()) return "expired";
  try {
    save({ token: data.token, expiresAt, username });
  } catch {
    return "storage";
  }
  return null;
}
