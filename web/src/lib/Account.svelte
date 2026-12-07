<script>
  import { onMount } from "svelte";
  import { api } from "./api.js";
  import { clock } from "./format.js";

  let { user, onLogout, onUserChanged } = $props();

  let currentPassword = $state("");
  let newPassword = $state("");
  let confirmPassword = $state("");
  let passwordMessage = $state("");
  let passwordError = $state("");
  let passwordBusy = $state(false);

  let enroll = $state(null);
  let enableCode = $state("");
  let disablePassword = $state("");
  let disableCode = $state("");
  let totpMessage = $state("");
  let totpError = $state("");
  let totpBusy = $state(false);

  let audit = $state([]);
  let auditError = $state("");

  async function loadAudit() {
    try {
      const data = await api.audit();
      audit = data.entries ?? [];
      auditError = "";
    } catch (err) {
      auditError = err.message || "could not load audit log";
    }
  }

  onMount(loadAudit);

  async function changePassword(event) {
    event.preventDefault();
    passwordMessage = "";
    passwordError = "";
    if (newPassword !== confirmPassword) {
      passwordError = "new passwords do not match";
      return;
    }
    passwordBusy = true;
    try {
      await api.changePassword({
        current_password: currentPassword,
        new_password: newPassword,
      });
      currentPassword = "";
      newPassword = "";
      confirmPassword = "";
      passwordMessage = "Password updated and other sessions signed out.";
      await loadAudit();
    } catch (err) {
      passwordError = err.message || "could not update password";
    } finally {
      passwordBusy = false;
    }
  }

  async function startTOTP() {
    totpMessage = "";
    totpError = "";
    totpBusy = true;
    try {
      enroll = await api.totpStart();
    } catch (err) {
      totpError = err.message || "could not start enrollment";
    } finally {
      totpBusy = false;
    }
  }

  async function enableTOTP(event) {
    event.preventDefault();
    totpMessage = "";
    totpError = "";
    totpBusy = true;
    try {
      await api.totpEnable(enableCode.trim());
      enroll = null;
      enableCode = "";
      totpMessage = "Two-factor authentication is enabled.";
      onUserChanged?.({ ...user, totp_enabled: true });
      await loadAudit();
    } catch (err) {
      totpError = err.message || "could not enable two-factor authentication";
    } finally {
      totpBusy = false;
    }
  }

  async function disableTOTP(event) {
    event.preventDefault();
    totpMessage = "";
    totpError = "";
    totpBusy = true;
    try {
      await api.totpDisable({
        password: disablePassword,
        code: disableCode.trim(),
      });
      disablePassword = "";
      disableCode = "";
      totpMessage = "Two-factor authentication is disabled.";
      onUserChanged?.({ ...user, totp_enabled: false });
      await loadAudit();
    } catch (err) {
      totpError = err.message || "could not disable two-factor authentication";
    } finally {
      totpBusy = false;
    }
  }
</script>

<section class="space-y-5">
  <div class="flex flex-wrap items-center justify-between gap-3">
    <div>
      <h1 class="text-2xl font-semibold tracking-tight text-slate-100">Account</h1>
      <p class="mt-1 text-sm text-slate-500">
        Signed in as <span class="font-mono text-slate-300">{user.username}</span>
      </p>
    </div>
    <button
      type="button"
      onclick={onLogout}
      class="rounded-lg border border-slate-700 px-3 py-1.5 font-mono text-xs text-slate-400 transition hover:border-rose-500/40 hover:text-rose-300"
    >
      sign out
    </button>
  </div>

  <div class="grid gap-4 lg:grid-cols-2">
    <article class="rounded-xl border border-slate-800/80 bg-slate-900/40 p-4">
      <h2 class="text-sm font-semibold text-slate-200">Password</h2>
      <form class="mt-3 space-y-3" onsubmit={changePassword}>
        <label class="block">
          <span class="text-[11px] uppercase tracking-wider text-slate-500">current password</span>
          <input
            bind:value={currentPassword}
            type="password"
            autocomplete="current-password"
            required
            class="mt-1 w-full rounded-lg border border-slate-800 bg-slate-950/70 px-3 py-2 text-sm text-slate-200 outline-none focus:border-emerald-500/50"
          />
        </label>
        <div class="grid gap-3 sm:grid-cols-2">
          <label class="block">
            <span class="text-[11px] uppercase tracking-wider text-slate-500">new password</span>
            <input
              bind:value={newPassword}
              type="password"
              autocomplete="new-password"
              required
              class="mt-1 w-full rounded-lg border border-slate-800 bg-slate-950/70 px-3 py-2 text-sm text-slate-200 outline-none focus:border-emerald-500/50"
            />
          </label>
          <label class="block">
            <span class="text-[11px] uppercase tracking-wider text-slate-500">confirm</span>
            <input
              bind:value={confirmPassword}
              type="password"
              autocomplete="new-password"
              required
              class="mt-1 w-full rounded-lg border border-slate-800 bg-slate-950/70 px-3 py-2 text-sm text-slate-200 outline-none focus:border-emerald-500/50"
            />
          </label>
        </div>
        {#if passwordMessage}
          <p class="text-xs text-emerald-300">{passwordMessage}</p>
        {/if}
        {#if passwordError}
          <p class="text-xs text-rose-300">{passwordError}</p>
        {/if}
        <button
          type="submit"
          disabled={passwordBusy}
          class="rounded-lg bg-emerald-500/15 px-3 py-1.5 text-sm font-medium text-emerald-300 ring-1 ring-inset ring-emerald-500/30 hover:bg-emerald-500/20 disabled:opacity-50"
        >
          {passwordBusy ? "updating…" : "update password"}
        </button>
      </form>
    </article>

    <article class="rounded-xl border border-slate-800/80 bg-slate-900/40 p-4">
      <div class="flex items-start justify-between gap-3">
        <div>
          <h2 class="text-sm font-semibold text-slate-200">Two-factor authentication</h2>
          <p class="mt-1 text-xs text-slate-500">
            A six-digit code from an authenticator app is required at sign-in.
          </p>
        </div>
        <span
          class="rounded-full border px-2 py-0.5 font-mono text-[10px] uppercase tracking-wider {user.totp_enabled
            ? 'border-emerald-500/40 bg-emerald-500/10 text-emerald-300'
            : 'border-slate-700 text-slate-500'}"
        >
          {user.totp_enabled ? "enabled" : "off"}
        </span>
      </div>

      {#if totpMessage}
        <p class="mt-3 text-xs text-emerald-300">{totpMessage}</p>
      {/if}
      {#if totpError}
        <p class="mt-3 text-xs text-rose-300">{totpError}</p>
      {/if}

      {#if !user.totp_enabled}
        {#if enroll}
          <form class="mt-4 space-y-3" onsubmit={enableTOTP}>
            <div>
              <span class="text-[11px] uppercase tracking-wider text-slate-500">manual entry secret</span>
              <pre class="mt-1 overflow-x-auto rounded-lg border border-slate-800 bg-slate-950/80 px-3 py-2 font-mono text-xs text-emerald-300">{enroll.secret}</pre>
            </div>
            <div>
              <span class="text-[11px] uppercase tracking-wider text-slate-500">otpauth uri</span>
              <pre class="mt-1 overflow-x-auto rounded-lg border border-slate-800 bg-slate-950/80 px-3 py-2 font-mono text-[10.5px] text-slate-400">{enroll.otpauth_url}</pre>
            </div>
            <label class="block">
              <span class="text-[11px] uppercase tracking-wider text-slate-500">code from app</span>
              <input
                bind:value={enableCode}
                type="text"
                inputmode="numeric"
                autocomplete="one-time-code"
                pattern="[0-9]{6}"
                maxlength="6"
                required
                class="mt-1 w-full rounded-lg border border-slate-800 bg-slate-950/70 px-3 py-2 font-mono text-lg tracking-[0.35em] text-slate-200 outline-none focus:border-emerald-500/50"
              />
            </label>
            <div class="flex gap-2">
              <button
                type="submit"
                disabled={totpBusy}
                class="rounded-lg bg-emerald-500/15 px-3 py-1.5 text-sm font-medium text-emerald-300 ring-1 ring-inset ring-emerald-500/30 hover:bg-emerald-500/20 disabled:opacity-50"
              >
                {totpBusy ? "verifying…" : "enable"}
              </button>
              <button
                type="button"
                onclick={() => (enroll = null)}
                class="rounded-lg border border-slate-700 px-3 py-1.5 text-sm text-slate-400 hover:text-slate-200"
              >
                cancel
              </button>
            </div>
          </form>
        {:else}
          <button
            type="button"
            onclick={startTOTP}
            disabled={totpBusy}
            class="mt-4 rounded-lg bg-emerald-500/15 px-3 py-1.5 text-sm font-medium text-emerald-300 ring-1 ring-inset ring-emerald-500/30 hover:bg-emerald-500/20 disabled:opacity-50"
          >
            {totpBusy ? "starting…" : "enable two-factor"}
          </button>
        {/if}
      {:else}
        <form class="mt-4 space-y-3" onsubmit={disableTOTP}>
          <label class="block">
            <span class="text-[11px] uppercase tracking-wider text-slate-500">password</span>
            <input
              bind:value={disablePassword}
              type="password"
              autocomplete="current-password"
              required
              class="mt-1 w-full rounded-lg border border-slate-800 bg-slate-950/70 px-3 py-2 text-sm text-slate-200 outline-none focus:border-emerald-500/50"
            />
          </label>
          <label class="block">
            <span class="text-[11px] uppercase tracking-wider text-slate-500">current code</span>
            <input
              bind:value={disableCode}
              type="text"
              inputmode="numeric"
              autocomplete="one-time-code"
              pattern="[0-9]{6}"
              maxlength="6"
              required
              class="mt-1 w-full rounded-lg border border-slate-800 bg-slate-950/70 px-3 py-2 font-mono text-lg tracking-[0.35em] text-slate-200 outline-none focus:border-emerald-500/50"
            />
          </label>
          <button
            type="submit"
            disabled={totpBusy}
            class="rounded-lg border border-rose-500/30 bg-rose-500/10 px-3 py-1.5 text-sm font-medium text-rose-300 hover:bg-rose-500/15 disabled:opacity-50"
          >
            {totpBusy ? "disabling…" : "disable two-factor"}
          </button>
        </form>
      {/if}
    </article>
  </div>

  <article class="rounded-xl border border-slate-800/80 bg-slate-900/40 p-4">
    <div class="flex items-center justify-between">
      <h2 class="text-sm font-semibold text-slate-200">Recent activity</h2>
      <button
        type="button"
        onclick={loadAudit}
        class="font-mono text-[11px] text-slate-500 hover:text-slate-300"
      >
        refresh
      </button>
    </div>
    {#if auditError}
      <p class="mt-3 text-xs text-rose-300">{auditError}</p>
    {:else if audit.length === 0}
      <p class="mt-3 text-xs text-slate-500">No audit entries yet.</p>
    {:else}
      <div class="mt-3 overflow-x-auto">
        <table class="w-full border-collapse text-left">
          <thead>
            <tr class="border-b border-slate-800">
              <th class="pb-2 pr-3 text-[10px] font-medium uppercase tracking-wider text-slate-500">when</th>
              <th class="pb-2 pr-3 text-[10px] font-medium uppercase tracking-wider text-slate-500">action</th>
              <th class="pb-2 pr-3 text-[10px] font-medium uppercase tracking-wider text-slate-500">target</th>
              <th class="pb-2 text-[10px] font-medium uppercase tracking-wider text-slate-500">ip</th>
            </tr>
          </thead>
          <tbody>
            {#each audit as entry (entry.id)}
              <tr class="border-b border-slate-800/50 last:border-0">
                <td class="py-2 pr-3 font-mono text-[11px] text-slate-500">{clock(entry.created_at)}</td>
                <td class="py-2 pr-3 font-mono text-[11px] text-slate-300">{entry.action}</td>
                <td class="py-2 pr-3 font-mono text-[11px] text-slate-400">{entry.target || "—"}</td>
                <td class="py-2 font-mono text-[11px] text-slate-500">{entry.ip || "—"}</td>
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
    {/if}
  </article>
</section>
