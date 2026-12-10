export class ApiError extends Error {
    constructor(public status: number, message: string) { super(message); }
}
export async function request<T>(path: string, method = "GET", data?: unknown): Promise<T> {
    const headers: Record<string, string> = {};
    if (method !== "GET") {
        headers["Content-Type"] = "application/json";
        const name = location.protocol === "http:" ? "sms2gram_csrf_http=" : "sms2gram_csrf=";
        headers["X-CSRF-Token"] = document.cookie.split("; ").find(cookie => cookie.startsWith(name))?.slice(name.length) ?? "";
    }
    const res = await fetch("/api/" + path, { method, headers, body: JSON.stringify(data), cache: "no-store" });
    if (!res.ok) {
        if (res.status === 401 && path !== "login")
            window.dispatchEvent(new Event("sessionexpired"));
        throw new ApiError(res.status, (await res.text()).trim());
    }
    return res.status === 204 || res.status === 202 ? undefined as T : res.json();
}
export const api = {
    authStatus: () => request<{
        password_set: boolean;
    }>("auth/status"),
    login: (password: string) => request("login", "POST", { password }),
    setPassword: (new_password: string, current_password = "") => request("password", "POST", { new_password, current_password })
};
