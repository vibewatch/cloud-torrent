import { test, expect } from '@playwright/test';

const authServer = process.env.E2E_AUTH_URL;
const setupToken = process.env.E2E_AUTH_SETUP_TOKEN;

test.describe('real authenticated server: setup, invites, RBAC & 60s pairing', () => {
  test.skip(!authServer || !setupToken, 'Set E2E_AUTH_URL and E2E_AUTH_SETUP_TOKEN to run real authenticated browser tests.');
  test.describe.configure({ mode: 'serial', timeout: 90000 });

  test('first-run setup, 60s mobile pairing, admin email invite activation, and member RBAC redaction', async ({ browser }) => {
    const adminCtx = await browser.newContext({ baseURL: authServer });
    const adminPage = await adminCtx.newPage();

    // 1. Unauthenticated root redirects to /login with First-Run Setup form.
    await adminPage.goto('/');
    await expect(adminPage).toHaveURL(/\/login$/);
    await expect(adminPage.locator('#setup-form')).toBeVisible();

    await adminPage.locator('#setup-form input[name="setupToken"]').fill(setupToken);
    await adminPage.locator('#setup-form input[name="username"]').fill('owner@example.com');
    await adminPage.locator('#setup-form input[name="password"]').fill('OwnerPass123!');
    await adminPage.locator('#setup-form button[type="submit"]').click();

    await expect(adminPage).toHaveURL(new RegExp(`^${authServer.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}/`));
    await expect(adminPage.locator('#connection')).toHaveText('Connected');

    // 2. Open Settings -> Devices, sync & fleet and generate a 60s one-time mobile pairing QR code.
    await adminPage.getByRole('button', { name: 'Settings' }).click();
    await adminPage.locator('#settings-tab-ecosystem').click();
    await expect(adminPage.locator('#mobile-pairing-code')).toBeVisible();
    await adminPage.locator('#mobile-pairing-code').click();
    await expect(adminPage.locator('#mobile-pairing-uri')).toHaveValue(/code=[a-f0-9]+/i);
    const pairUri = await adminPage.locator('#mobile-pairing-uri').inputValue();
    const pairCode = new URL(pairUri).searchParams.get('code');
    expect(pairCode).toBeTruthy();

    // Exchange one-time code for a revocable Bearer device token and confirm single-use.
    const exchangeRes = await adminPage.request.post(`${authServer}/api/auth/device/exchange`, {
      data: { code: pairCode, deviceName: 'Playwright Phone' },
    });
    expect(exchangeRes.status()).toBe(200);
    const exchanged = await exchangeRes.json();
    expect(exchanged.token).toMatch(/^ct_dev_/);

    const replayRes = await adminPage.request.post(`${authServer}/api/auth/device/exchange`, {
      data: { code: pairCode, deviceName: 'Replay Phone' },
    });
    expect(replayRes.status()).toBe(401);

    // 3. Switch to Settings -> Profiles, security & system -> invite friend@example.com as Member.
    await adminPage.locator('#settings-tab-security').click();
    await expect(adminPage.getByLabel('Invite email')).toBeVisible();
    await adminPage.getByLabel('Invite email').fill('friend@example.com');
    await adminPage.getByLabel('Role').first().selectOption('member');
    await adminPage.getByRole('button', { name: 'Create invite' }).click();
    const inviteInput = adminPage.getByLabel('Invite link');
    await expect(inviteInput).toHaveValue(/\/login\?invite=/);
    const inviteUrl = await inviteInput.inputValue();

    // 4. Open a fresh unauthenticated context as the invited friend -> activate with email + password!
    const memberCtx = await browser.newContext({ baseURL: authServer });
    const memberPage = await memberCtx.newPage();
    await memberPage.goto(inviteUrl);
    await expect(memberPage.locator('#invite-form')).toBeVisible();
    await expect(memberPage.locator('#invite-email')).toHaveValue('friend@example.com');
    await memberPage.locator('#invite-form input[name="password"]').fill('FriendPass123!');
    await memberPage.locator('#invite-form button[type="submit"]').click();

    await expect(memberPage).toHaveURL(new RegExp(`^${authServer.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}/`));
    await expect(memberPage.locator('#connection')).toHaveText('Connected');

    // 5. Verify member receives redacted /api/state (no host paths) and is blocked from admin endpoints.
    const memberState = await memberPage.evaluate(async () => {
      const stateRes = await fetch('/api/state');
      const state = await stateRes.json();
      const cfgRes = await fetch('/api/configure', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: '{}',
      });
      const diagRes = await fetch('/api/diagnostics');
      return {
        downloadDir: state.Config?.DownloadDirectory ?? '',
        configDir: state.Storage?.ConfigDirectory ?? '',
        configureStatus: cfgRes.status,
        diagnosticsStatus: diagRes.status,
      };
    });
    expect(memberState.downloadDir).toBe('');
    expect(memberState.configDir).toBe('');
    expect(memberState.configureStatus).toBe(403);
    expect(memberState.diagnosticsStatus).toBe(403);

    // 6. Verify logout revokes session server-side and redirects back to /login.
    const logoutStatus = await memberPage.evaluate(async () => {
      const r = await fetch('/api/auth/logout', { method: 'POST' });
      const check = await fetch('/api/state');
      return { logout: r.status, after: check.status };
    });
    expect(logoutStatus.logout).toBe(200);
    expect(logoutStatus.after).toBe(401);

    await memberCtx.close();
    await adminCtx.close();
  });
});
