<template>
    <div>
        <div class="flex items-center justify-between mb-6">
            <h2 class="text-xl font-bold text-neutral-800 dark:text-neutral-100">Users</h2>
            <button
                v-if="!loading && !error"
                @click="openAddUser"
                class="bg-emerald-600 hover:bg-emerald-700 text-white px-4 py-2 rounded-lg text-sm"
            >Add user</button>
        </div>

        <div
            v-if="!loading && pauses.length"
            class="mb-4 flex flex-wrap items-center justify-between gap-3 rounded-lg border border-red-200 bg-red-50 px-4 py-3 text-sm text-red-800 dark:border-red-900 dark:bg-red-950/40 dark:text-red-200"
            role="status"
        >
            <span>
                Too many wrong passwords paused sign-in from
                {{ pauses.length === 1 ? "one address" : `${pauses.length} addresses` }}
                ({{ pauses.map((p) => p.address).join(", ") }}) until
                {{ formatTime(pauses[pauses.length - 1].paused_until) }}.
            </span>
            <button @click="liftPauses" class="font-medium underline hover:no-underline">Lift pause</button>
        </div>

        <div v-if="loading" class="text-center py-12 text-neutral-500 dark:text-neutral-400">Loading...</div>

        <div v-else-if="error" class="text-center py-12 text-red-500 dark:text-red-400">
            <p class="mb-4">{{ error }}</p>
            <button @click="fetchData" class="bg-emerald-600 hover:bg-emerald-700 text-white px-4 py-2 rounded-lg">Retry</button>
        </div>

        <div v-else-if="users.length === 0" class="text-center py-12 text-neutral-500 dark:text-neutral-400">
            No users registered.
        </div>

        <div v-else class="bg-white dark:bg-neutral-800 rounded-xl shadow overflow-hidden border border-neutral-200 dark:border-neutral-700">
            <table class="w-full text-sm text-left">
                <thead class="text-xs uppercase tracking-wider text-neutral-500 dark:text-neutral-400 bg-neutral-50 dark:bg-neutral-700/50">
                    <tr>
                        <th class="px-6 py-3">Username</th>
                        <th class="px-6 py-3">Role</th>
                        <th class="px-6 py-3">Created</th>
                        <th class="px-6 py-3 w-40">Actions</th>
                    </tr>
                </thead>
                <tbody class="divide-y divide-neutral-100 dark:divide-neutral-700">
                    <tr v-for="user in users" :key="user.id" class="hover:bg-neutral-50 dark:hover:bg-neutral-700/40">
                        <td class="px-6 py-4 font-medium text-neutral-900 dark:text-neutral-100">
                            {{ user.username }}
                            <span
                                v-if="user.locked_until"
                                class="mt-1 block text-xs font-normal text-red-700 dark:text-red-300"
                            >Sign-in locked until {{ formatTime(user.locked_until) }}</span>
                        </td>
                        <td class="px-6 py-4">
                            <select
                                :value="user.role_id"
                                @change="updateRole(user, $event.target.value)"
                                class="px-2 py-1 border border-neutral-300 dark:border-neutral-600 bg-white dark:bg-neutral-700 rounded text-sm focus:outline-none focus:ring-2 focus:ring-emerald-500 text-neutral-900 dark:text-neutral-100"
                            >
                                <option v-for="role in roles" :key="role.id" :value="role.id">{{ role.name }}</option>
                            </select>
                        </td>
                        <td class="px-6 py-4 text-neutral-500 dark:text-neutral-400 text-xs">
                            {{ formatDate(user.created_at) }}
                        </td>
                        <td class="px-6 py-4">
                            <div class="flex flex-wrap gap-x-4 gap-y-1">
                                <button
                                    @click="openResetPassword(user)"
                                    class="text-sm text-emerald-600 dark:text-emerald-400 hover:text-emerald-800 dark:hover:text-emerald-300 transition-colors"
                                >Reset Password</button>
                                <button
                                    @click="signOutEverywhere(user)"
                                    class="text-sm text-neutral-600 dark:text-neutral-400 hover:text-neutral-900 dark:hover:text-neutral-100 transition-colors"
                                >Sign out everywhere</button>
                                <button
                                    v-if="user.locked_until"
                                    @click="unlock(user)"
                                    class="text-sm text-red-700 dark:text-red-300 hover:text-red-900 dark:hover:text-red-200 transition-colors"
                                >Unlock</button>
                            </div>
                        </td>
                    </tr>
                </tbody>
            </table>
        </div>

        <!-- Add User Modal -->
        <div v-if="adding" class="fixed inset-0 z-50 flex items-center justify-center">
            <div class="absolute inset-0 bg-black/40" @click="closeAddUser"></div>
            <div class="relative bg-white dark:bg-neutral-800 rounded-xl shadow-xl p-6 w-full max-w-md mx-4">
                <h3 class="text-lg font-semibold text-neutral-800 dark:text-neutral-100 mb-4">Add user</h3>
                <form @submit.prevent="addUser">
                    <div class="mb-4">
                        <label for="new-username" class="block text-sm font-medium text-neutral-700 dark:text-neutral-300 mb-1">Username</label>
                        <input
                            id="new-username"
                            v-model="newUser.username"
                            required
                            minlength="3"
                            maxlength="15"
                            pattern="[A-Za-z0-9_]+"
                            autocomplete="off"
                            placeholder="Letters, numbers and _ (3 to 15)"
                            class="w-full px-3 py-2 border border-neutral-300 dark:border-neutral-600 bg-white dark:bg-neutral-700 rounded-lg focus:outline-none focus:ring-2 focus:ring-emerald-500 text-neutral-900 dark:text-neutral-100"
                        />
                    </div>
                    <div class="mb-4">
                        <label for="new-role" class="block text-sm font-medium text-neutral-700 dark:text-neutral-300 mb-1">Role</label>
                        <select id="new-role" v-model.number="newUser.role_id" required class="w-full px-3 py-2 border border-neutral-300 dark:border-neutral-600 bg-white dark:bg-neutral-700 rounded-lg focus:outline-none focus:ring-2 focus:ring-emerald-500 text-neutral-900 dark:text-neutral-100">
                            <option disabled value="">Choose a role</option>
                            <option v-for="role in roles" :key="role.id" :value="role.id">{{ role.name }}</option>
                        </select>
                    </div>
                    <div class="mb-4">
                        <label for="new-password" class="block text-sm font-medium text-neutral-700 dark:text-neutral-300 mb-1">Starting password</label>
                        <input
                            id="new-password"
                            v-model="newUser.password"
                            type="password"
                            required
                            minlength="10"
                            autocomplete="new-password"
                            placeholder="At least 10 characters, not a common password"
                            class="w-full px-3 py-2 border border-neutral-300 dark:border-neutral-600 bg-white dark:bg-neutral-700 rounded-lg focus:outline-none focus:ring-2 focus:ring-emerald-500 text-neutral-900 dark:text-neutral-100"
                        />
                    </div>
                    <div class="mb-4">
                        <label for="new-password-confirm" class="block text-sm font-medium text-neutral-700 dark:text-neutral-300 mb-1">Confirm password</label>
                        <input
                            id="new-password-confirm"
                            v-model="newUser.confirm"
                            type="password"
                            required
                            autocomplete="new-password"
                            class="w-full px-3 py-2 border border-neutral-300 dark:border-neutral-600 bg-white dark:bg-neutral-700 rounded-lg focus:outline-none focus:ring-2 focus:ring-emerald-500 text-neutral-900 dark:text-neutral-100"
                        />
                    </div>
                    <div v-if="addError" class="mb-4 text-sm text-red-500" role="alert">{{ addError }}</div>
                    <div class="flex justify-end gap-3">
                        <button
                            type="button"
                            :disabled="saving"
                            @click="closeAddUser"
                            class="px-4 py-2 text-sm text-neutral-600 dark:text-neutral-300 hover:text-neutral-800 disabled:opacity-50 transition-colors"
                        >Cancel</button>
                        <button
                            type="submit"
                            :disabled="saving"
                            class="px-4 py-2 text-sm bg-emerald-600 hover:bg-emerald-700 text-white rounded-lg disabled:opacity-50 transition"
                        >{{ saving ? "Adding..." : "Add user" }}</button>
                    </div>
                </form>
            </div>
        </div>

        <!-- Reset Password Modal -->
        <div v-if="resetUser" class="fixed inset-0 z-50 flex items-center justify-center">
            <div class="absolute inset-0 bg-black/40" @click="closeResetPassword"></div>
            <div class="relative bg-white dark:bg-neutral-800 rounded-xl shadow-xl p-6 w-full max-w-md mx-4">
                <h3 class="text-lg font-semibold text-neutral-800 dark:text-neutral-100 mb-4">
                    Reset Password for {{ resetUser.username }}
                </h3>
                <form @submit.prevent="resetPassword">
                    <div class="mb-4">
                        <label class="block text-sm font-medium text-neutral-700 dark:text-neutral-300 mb-1">New Password</label>
                        <input
                            v-model="newPassword"
                            type="password"
                            required
                            minlength="10"
                            placeholder="At least 10 characters"
                            class="w-full px-3 py-2 border border-neutral-300 dark:border-neutral-600 bg-white dark:bg-neutral-700 rounded-lg focus:outline-none focus:ring-2 focus:ring-emerald-500 text-neutral-900 dark:text-neutral-100"
                        />
                    </div>
                    <div class="mb-4">
                        <label for="reset-password-confirm" class="block text-sm font-medium text-neutral-700 dark:text-neutral-300 mb-1">Confirm password</label>
                        <input
                            id="reset-password-confirm"
                            v-model="confirmPassword"
                            type="password"
                            required
                            autocomplete="new-password"
                            class="w-full px-3 py-2 border border-neutral-300 dark:border-neutral-600 bg-white dark:bg-neutral-700 rounded-lg focus:outline-none focus:ring-2 focus:ring-emerald-500 text-neutral-900 dark:text-neutral-100"
                        />
                    </div>
                    <div v-if="resetError" class="mb-4 text-sm text-red-500">{{ resetError }}</div>
                    <div class="flex justify-end gap-3">
                        <button
                            type="button"
                            :disabled="resetting"
                            @click="closeResetPassword"
                            class="px-4 py-2 text-sm text-neutral-600 dark:text-neutral-300 hover:text-neutral-800 disabled:opacity-50 transition-colors"
                        >Cancel</button>
                        <button
                            type="submit"
                            :disabled="resetting"
                            class="px-4 py-2 text-sm bg-emerald-600 hover:bg-emerald-700 text-white rounded-lg disabled:opacity-50 transition"
                        >{{ resetting ? "Resetting..." : "Reset" }}</button>
                    </div>
                </form>
            </div>
        </div>
    </div>
</template>

<script>
import { csrfFetch } from "../../lib/csrf.js";
import { readError } from "../../lib/api.js";
import { useConfirm } from "../../composables/useConfirm.js";
import { UserKey } from "../../composables/usePermissions.js";

const { confirm } = useConfirm();

export default {
    name: "UsersManager",
    inject: { currentUser: { from: UserKey, default: () => ({ value: { id: 0 } }) } },
    data() {
        return {
            users: [],
            roles: [],
            loading: true,
            error: null,
            resetUser: null,
            newPassword: "",
            confirmPassword: "",
            resetting: false,
            resetError: null,
            adding: false,
            newUser: { username: "", role_id: "", password: "", confirm: "" },
            saving: false,
            addError: null,
            pauses: [],
        };
    },
    mounted() {
        this.fetchData();
    },
    methods: {
        async fetchData() {
            this.loading = true;
            this.error = null;
            try {
                const [userRes, roleRes] = await Promise.all([
                    fetch("/admin/api/users"),
                    fetch("/admin/api/roles"),
                ]);
                if (!userRes.ok || !roleRes.ok) throw new Error("Failed to load data");
                this.users = await userRes.json();
                this.roles = await roleRes.json();
                // Optional: the page still works if the pauses can't be read.
                const pauseRes = await fetch("/admin/api/sign-in-pauses").catch(() => null);
                this.pauses = pauseRes?.ok ? await pauseRes.json() : [];
            } catch (e) {
                this.error = e.message || "Failed to load users";
            } finally {
                this.loading = false;
            }
        },
        async updateRole(user, newRoleId) {
            const previousRoleId = user.role_id;
            user.role_id = parseInt(newRoleId);
            try {
                const res = await csrfFetch(`/admin/api/users/${user.id}/role`, {
                    method: "POST",
                    headers: { "Content-Type": "application/json" },
                    body: JSON.stringify({ role_id: parseInt(newRoleId) }),
                });
                if (!res.ok) throw new Error("Failed to update role");
            } catch (e) {
                user.role_id = previousRoleId;
                alert("Failed to update role: " + e.message);
            }
        },
        openAddUser() {
            this.newUser = { username: "", role_id: "", password: "", confirm: "" };
            this.addError = null;
            this.adding = true;
        },
        // Stay open while saving, so the result (or an error such as a taken username) is seen.
        closeAddUser() {
            if (!this.saving) this.adding = false;
        },
        async addUser() {
            if (this.newUser.password !== this.newUser.confirm) {
                this.addError = "The passwords do not match.";
                return;
            }
            this.saving = true;
            this.addError = null;
            try {
                const res = await csrfFetch("/admin/api/users", {
                    method: "POST",
                    headers: { "Content-Type": "application/json" },
                    body: JSON.stringify({
                        username: this.newUser.username.trim(),
                        password: this.newUser.password,
                        role_id: this.newUser.role_id,
                    }),
                });
                if (!res.ok) {
                    const data = await res.json().catch(() => ({}));
                    throw new Error(data.error || "Failed to add user");
                }
                this.adding = false;
                await this.fetchData();
            } catch (e) {
                this.addError = e.message;
            } finally {
                this.saving = false;
            }
        },
        openResetPassword(user) {
            this.resetUser = user;
            this.newPassword = "";
            this.confirmPassword = "";
            this.resetError = null;
        },
        closeResetPassword() {
            if (!this.resetting) this.resetUser = null;
        },
        async resetPassword() {
            if (this.newPassword !== this.confirmPassword) {
                this.resetError = "The passwords do not match.";
                return;
            }
            this.resetting = true;
            this.resetError = null;
            try {
                const res = await csrfFetch(`/admin/api/users/${this.resetUser.id}/reset-password`, {
                    method: "POST",
                    headers: { "Content-Type": "application/json" },
                    body: JSON.stringify({ new_password: this.newPassword }),
                });
                if (!res.ok) {
                    const data = await res.json().catch(() => ({}));
                    throw new Error(data.error || "Failed to reset");
                }
                this.resetUser = null;
                alert("Password reset successfully.");
            } catch (e) {
                this.resetError = e.message;
            } finally {
                this.resetting = false;
            }
        },
        // Ends every session the user has, on every device: for a lost phone or a shared password.
        async signOutEverywhere(user) {
            // Your own account: the session you are using stays signed in (the server keeps it).
            const self = user.id === this.currentUser?.value?.id;
            await confirm({
                title: self ? "Sign yourself out everywhere else?" : `Sign ${user.username} out everywhere?`,
                message: self
                    ? "Every other device signed in as you is signed out straight away. This one stays signed in."
                    : "They are signed out on every device straight away and must sign in again. Anything they haven't saved stays on their screen.",
                confirmLabel: "Sign out everywhere",
                busyLabel: "Signing out...",
                run: async () => {
                    const res = await csrfFetch(`/admin/api/users/${user.id}/sign-out`, { method: "POST" });
                    if (!res.ok) throw new Error((await readError(res, "Couldn't sign them out.")).message);
                },
            });
        },
        // Too many wrong passwords lock a user's sign-in for 15 minutes (T-150); this ends it now.
        async unlock(user) {
            await confirm({
                title: `Unlock ${user.username}?`,
                message: "They can try to sign in again straight away, and their wrong passwords are forgotten.",
                confirmLabel: "Unlock",
                busyLabel: "Unlocking...",
                run: async () => {
                    const res = await csrfFetch(`/admin/api/users/${user.id}/unlock`, { method: "POST" });
                    if (!res.ok) throw new Error((await readError(res, "Couldn't unlock them.")).message);
                    await this.fetchData();
                },
            });
        },
        // Lifts every address pause, e.g. when the shop's tills share one address.
        async liftPauses() {
            await confirm({
                title: "Lift the sign-in pause?",
                message: "Sign-in works again straight away from the paused addresses. Wrong passwords for each username are still counted.",
                confirmLabel: "Lift pause",
                busyLabel: "Lifting...",
                run: async () => {
                    const res = await csrfFetch("/admin/api/sign-in-pauses", { method: "DELETE" });
                    if (!res.ok) throw new Error((await readError(res, "Couldn't lift the pause.")).message);
                    await this.fetchData();
                },
            });
        },
        formatTime(d) {
            return new Date(d).toLocaleTimeString("en-US", { hour: "numeric", minute: "2-digit" });
        },
        formatDate(d) {
            if (!d) return "—";
            return new Date(d).toLocaleDateString("en-US", { year: "numeric", month: "long", day: "numeric" });
        },
    },
};
</script>
