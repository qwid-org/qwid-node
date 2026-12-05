// QWID public wallet website (moved out of index.html for a strict CSP, SALE-8).
let currentUser = null;
let accountData = null;
let statsInterval = null;

// --- Utility ---
function showMessage(text, isError) {
    const el = document.getElementById('message');
    el.textContent = text;
    el.style.display = 'block';
    el.style.background = isError ? 'rgba(255,0,0,0.9)' : 'rgba(0,200,100,0.9)';
    el.style.color = '#fff';
    setTimeout(() => el.style.display = 'none', 4000);
}

function setAlert(id, text, isError) {
    const el = document.getElementById(id);
    if (!el) return;
    if (!text) { el.innerHTML = ''; return; }
    // textContent, not innerHTML: alert texts include server-echoed strings.
    const div = document.createElement('div');
    div.className = 'alert ' + (isError ? 'alert-error' : 'alert-success');
    div.textContent = text;
    el.innerHTML = '';
    el.appendChild(div);
}

async function api(url, opts) {
    const res = await fetch(url, opts);
    const data = await res.json();
    if (!res.ok) throw new Error(data.error || 'Request failed');
    return data;
}

function truncAddr(addr) {
    if (!addr || addr.length < 16) return addr || '-';
    return addr.slice(0, 10) + '...' + addr.slice(-8);
}

// --- Auth ---
async function login() {
    const username = document.getElementById('auth-username').value.trim();
    const password = document.getElementById('auth-password').value;
    if (!username || !password) { setAlert('auth-alert', 'Enter your email and password', true); return; }
    try {
        const data = await api('/api/login', {
            method: 'POST',
            headers: {'Content-Type': 'application/json'},
            body: JSON.stringify({username, password})
        });
        currentUser = {username: data.username, address: data.address,
            email: data.email, emailVerified: data.emailVerified, welcomePaid: data.welcomePaid};
        enterApp();
    } catch(e) {
        setAlert('auth-alert', e.message, true);
    }
}

async function register() {
    const email = document.getElementById('auth-username').value.trim();
    const password = document.getElementById('auth-password').value;
    if (!email || !password) { setAlert('auth-alert', 'Enter your email and password', true); return; }
    if (!email.includes('@')) { setAlert('auth-alert', 'Enter a valid email address - you receive 15 test QWD once it is confirmed', true); return; }
    if (password.length < 8) { setAlert('auth-alert', 'Password must be at least 8 characters', true); return; }
    try {
        const data = await api('/api/register', {
            method: 'POST',
            headers: {'Content-Type': 'application/json'},
            body: JSON.stringify({email, password})
        });
        setAlert('auth-alert', data.message || ('Account created! Address: ' + data.address + '. Please login.'), false);
    } catch(e) {
        setAlert('auth-alert', e.message, true);
    }
}

async function logout() {
    try { await api('/api/logout', {method: 'POST'}); } catch(e) {}
    currentUser = null;
    accountData = null;
    if (statsInterval) clearInterval(statsInterval);
    document.getElementById('app-screen').classList.add('hidden');
    document.getElementById('auth-screen').classList.remove('hidden');
    document.getElementById('auth-password').value = '';
}

async function checkSession() {
    try {
        const data = await api('/api/session');
        currentUser = {username: data.username, address: data.address,
            email: data.email, emailVerified: data.emailVerified, welcomePaid: data.welcomePaid};
        enterApp();
    } catch(e) {
        // Not logged in
    }
}

function enterApp() {
    document.getElementById('auth-screen').classList.add('hidden');
    document.getElementById('app-screen').classList.remove('hidden');
    document.getElementById('user-btn').textContent = currentUser.username;
    updateEmailBanner();
    loadDashboard();
    statsInterval = setInterval(loadStats, 10000);
}

// --- Email confirmation / welcome QWD ---
function updateEmailBanner() {
    const banner = document.getElementById('email-banner');
    const text = document.getElementById('email-banner-text');
    const btn = document.getElementById('email-banner-btn');
    if (!currentUser || !currentUser.email || (currentUser.emailVerified && currentUser.welcomePaid)) {
        banner.classList.add('hidden');
        return;
    }
    if (!currentUser.emailVerified) {
        text.textContent = 'Confirm your email (' + currentUser.email + ') with the link we sent to receive 15 test QWD.';
        btn.textContent = 'Resend confirmation';
    } else {
        text.textContent = 'Your email is confirmed. Your 15 test QWD welcome payment has not gone out yet.';
        btn.textContent = 'Claim welcome QWD';
    }
    banner.classList.remove('hidden');
}

async function resendVerification() {
    try {
        const data = await api('/api/email/resend', {method: 'POST'});
        showMessage(data.message || 'Done', false);
        const s = await api('/api/session');
        Object.assign(currentUser, {email: s.email, emailVerified: s.emailVerified, welcomePaid: s.welcomePaid});
        updateEmailBanner();
    } catch(e) {
        showMessage(e.message, true);
    }
}

// --- Tabs ---
function showTab(name) {
    document.querySelectorAll('.panel').forEach(p => p.classList.remove('active'));
    document.querySelectorAll('.tab').forEach(t => t.classList.remove('active'));
    document.getElementById('panel-' + name).classList.add('active');
    const tabs = document.querySelectorAll('.tab');
    const names = ['dashboard','send','staking','history','dex','tokens','explorer','buy'];
    const idx = names.indexOf(name);
    if (idx >= 0) tabs[idx].classList.add('active');

    if (name === 'history') loadHistory();
    if (name === 'dex') loadTokens();
    if (name === 'dashboard') loadDashboard();
    if (name === 'buy' && window.QwidSale) window.QwidSale.open();
}

// --- User Menu ---
function toggleUserMenu() {
    document.getElementById('user-dropdown').classList.toggle('show');
}
document.addEventListener('click', function(e) {
    if (!e.target.closest('.user-menu')) {
        document.getElementById('user-dropdown').classList.remove('show');
    }
});

// --- Dashboard ---
async function loadDashboard() {
    loadStats();
    loadAccount();
}

async function loadStats() {
    try {
        const data = await api('/api/stats');
        document.getElementById('stat-height').textContent = data.height;
        document.getElementById('stat-tps').textContent = (data.tps || 0).toFixed(2);
        document.getElementById('stat-difficulty').textContent = data.difficulty;
        document.getElementById('stat-price').textContent = (data.priceOracle || 0).toFixed(4);
        document.getElementById('header-height').textContent = 'Block ' + data.height;
        const dot = document.getElementById('sync-dot');
        if (data.syncing) { dot.classList.remove('synced'); } else { dot.classList.add('synced'); }
    } catch(e) {}
}

async function loadAccount() {
    try {
        const data = await api('/api/account');
        accountData = data;
        document.getElementById('dash-balance').textContent = (data.balance || 0).toFixed(8);
        document.getElementById('dash-total').textContent = (data.totalHoldings || 0).toFixed(8);
        document.getElementById('dash-staked').textContent = (data.stakedAmount || 0).toFixed(8);
        document.getElementById('dash-rewards').textContent = (data.rewardsAmount || 0).toFixed(8);
        document.getElementById('dash-locked').textContent = (data.lockedAmount || 0).toFixed(8);
        document.getElementById('dash-address').textContent = data.address;
        // Update staking panel too
        document.getElementById('stk-staked').textContent = (data.stakedAmount || 0).toFixed(8);
        document.getElementById('stk-rewards').textContent = (data.rewardsAmount || 0).toFixed(8);
        const details = document.getElementById('stk-details');
        details.innerHTML = '';
        if (data.stakingDetails && data.stakingDetails.length > 0) {
            data.stakingDetails.forEach(d => {
                details.innerHTML += `<div class="staking-row"><span>${escapeHtml(truncAddr(d.delegatedAddress))}</span><span>Staked: ${d.staked.toFixed(8)}</span><span>Rewards: ${d.rewards.toFixed(8)}</span></div>`;
            });
        }
    } catch(e) {
        console.error('loadAccount:', e);
    }
}

function copyAddress() {
    const addr = document.getElementById('dash-address').textContent;
    if (addr && addr !== '-') {
        navigator.clipboard.writeText(addr);
        showMessage('Address copied!', false);
    }
}

// --- Send ---
async function sendTransaction() {
    const recipient = document.getElementById('send-recipient').value.trim();
    const amount = parseFloat(document.getElementById('send-amount').value);
    const includePubKey = document.getElementById('send-pubkey').checked;
    const usePrimary = document.getElementById('send-primary').checked;

    // "Include public key" sends only the key registration that opens the
    // account; recipient and amount do not apply to it.
    if (!includePubKey) {
        if (!recipient) { setAlert('send-alert', 'Enter recipient', true); return; }
        if (!amount || amount <= 0) { setAlert('send-alert', 'Enter valid amount', true); return; }
    }
    setAlert('send-alert', '');

    try {
        const data = await api('/api/send', {
            method: 'POST',
            headers: {'Content-Type': 'application/json'},
            body: JSON.stringify({recipient, amount, includePubKey, usePrimaryEncryption: usePrimary})
        });
        setAlert('send-alert', (data.message || 'Transaction sent!') + ' Hash: ' + data.txHash, false);
        document.getElementById('send-amount').value = '';
        loadAccount();
    } catch(e) {
        setAlert('send-alert', e.message, true);
    }
}

// --- Staking ---
async function executeStaking() {
    const action = document.getElementById('stk-action').value;
    const delegatedAccount = document.getElementById('stk-delegated').value.trim();
    const amount = parseFloat(document.getElementById('stk-amount').value);
    const includePubKey = false; // the key is registered automatically (account opening)
    const usePrimary = document.getElementById('stk-primary').checked;

    if (!amount || amount <= 0) { setAlert('staking-alert', 'Enter valid amount', true); return; }
    setAlert('staking-alert', '');

    try {
        const data = await api('/api/staking/execute', {
            method: 'POST',
            headers: {'Content-Type': 'application/json'},
            body: JSON.stringify({action, delegatedAccount, amount, includePubKey, usePrimaryEncryption: usePrimary})
        });
        setAlert('staking-alert', 'Staking tx sent! Hash: ' + data.txHash, false);
        loadAccount();
    } catch(e) {
        setAlert('staking-alert', e.message, true);
    }
}

// --- History ---
async function loadHistory() {
    const body = document.getElementById('history-body');
    const loading = document.getElementById('history-loading');
    body.innerHTML = '';
    loading.classList.remove('hidden');
    try {
        const data = await api('/api/history');
        loading.classList.add('hidden');
        if (!data.transactions || data.transactions.length === 0) {
            body.innerHTML = '<tr><td colspan="5" style="color:#888;text-align:center">No transactions</td></tr>';
            return;
        }
        data.transactions.forEach(tx => {
            const isSent = tx.type === 'sent';
            const addr = isSent ? tx.recipient : tx.sender;
            body.innerHTML += `<tr>
                <td class="${isSent ? 'tx-type-sent' : 'tx-type-received'}">${isSent ? 'Sent' : 'Received'}</td>
                <td style="font-family:monospace;font-size:12px" title="${escapeHtml(addr)}">${escapeHtml(truncAddr(addr))}</td>
                <td>${(tx.amount || 0).toFixed(8)}</td>
                <td>${tx.height || '-'}</td>
                <td style="font-family:monospace;font-size:12px" title="${escapeHtml(tx.hash)}">${escapeHtml(truncAddr(tx.hash))}</td>
            </tr>`;
        });
    } catch(e) {
        loading.classList.add('hidden');
        body.innerHTML = '<tr><td colspan="5" style="color:#ff4757;text-align:center">' + escapeHtml(e.message) + '</td></tr>';
    }
}

// --- DEX ---
async function loadTokens() {
    try {
        const data = await api('/api/dex/tokens');
        const el = document.getElementById('dex-tokens');
        if (!data.tokens || Object.keys(data.tokens).length === 0) {
            el.innerHTML = '<div style="color:#888">No tokens found</div>';
            return;
        }
        let html = '<table class="tx-table"><thead><tr><th>Token</th><th>Address</th></tr></thead><tbody>';
        for (const [addr, info] of Object.entries(data.tokens)) {
            // Token names come from the CHAIN — an attacker's contract chooses
            // its own name() return, so this is hostile input on every node,
            // regardless of this site's own creation-form validation. Unescaped
            // interpolation here executed that name in every logged-in
            // visitor's session, with the session cookie attached
            // (QWID-2026-27). The address moves to a data attribute for the
            // same reason: inline onclick built by string pasting is an
            // injection surface even for "hex-looking" values.
            const name = typeof info === 'object' ? (info.name || info.symbol || addr) : info;
            html += `<tr><td>${escapeHtml(name)}</td><td style="font-family:monospace;font-size:12px;cursor:pointer" class="dex-token-pick" data-addr="${escapeHtml(addr)}" title="Click to select">${escapeHtml(truncAddr(addr))}</td></tr>`;
        }
        html += '</tbody></table>';
        el.innerHTML = html;
        el.querySelectorAll('.dex-token-pick').forEach(td => td.addEventListener('click', () => {
            const a = td.dataset.addr;
            for (const id of ['dex-trade-addr', 'dex-token-addr', 'dex-liq-addr']) {
                const f = document.getElementById(id);
                if (f) f.value = a;
            }
        }));
    } catch(e) {
        document.getElementById('dex-tokens').innerHTML = '<div style="color:#ff4757">' + escapeHtml(e.message) + '</div>';
    }
}

async function loadDexInfo() {
    const token = document.getElementById('dex-token-addr').value.trim();
    if (!token) return;
    try {
        const data = await api('/api/dex/info?token=' + token);
        const el = document.getElementById('dex-pool-info');
        let html = '<div class="stats-grid">';
        if (data.pool) {
            const tp = data.pool.tokenPool || 0;
            const cp = data.pool.coinPool || 0;
            const price = tp > 0 ? cp / tp : 0;
            html += `<div class="stat-item"><div class="stat-label">Token Price</div><div class="stat-value highlight">${price > 0 ? price.toFixed(8) : 'N/A'} QWD</div></div>`;
            html += `<div class="stat-item"><div class="stat-label">Token Pool</div><div class="stat-value">${tp.toFixed(8)}</div></div>`;
            html += `<div class="stat-item"><div class="stat-label">QWD Pool</div><div class="stat-value">${cp.toFixed(8)}</div></div>`;
        }
        if (data.holdings && data.holdings.tokenBalance !== undefined) {
            html += `<div class="stat-item"><div class="stat-label">Your Token Balance</div><div class="stat-value highlight">${(data.holdings.tokenBalance || 0).toFixed(8)}</div></div>`;
        }
        html += '</div>';
        el.innerHTML = html;
    } catch(e) {
        document.getElementById('dex-pool-info').innerHTML = '<div style="color:#ff4757">' + escapeHtml(e.message) + '</div>';
    }
}

async function tradeDex() {
    const tokenAddress = document.getElementById('dex-trade-addr').value.trim();
    const action = document.getElementById('dex-action').value;
    const amount = parseFloat(document.getElementById('dex-amount').value);
    const limit = parseFloat(document.getElementById('dex-limit').value) || 0;
    if (!tokenAddress) { setAlert('dex-alert', 'Enter token address', true); return; }
    if (!amount || amount <= 0) { setAlert('dex-alert', 'Enter valid amount', true); return; }
    setAlert('dex-alert', '');
    try {
        const data = await api('/api/dex/trade', {
            method: 'POST',
            headers: {'Content-Type': 'application/json'},
            body: JSON.stringify({tokenAddress, action, amount, limit, usePrimaryEncryption: true})
        });
        setAlert('dex-alert', 'Trade executed! Hash: ' + data.txHash, false);
    } catch(e) {
        setAlert('dex-alert', e.message, true);
    }
}

async function executeDex() {
    const tokenAddress = document.getElementById('dex-liq-addr').value.trim();
    const operation = document.getElementById('dex-liq-op').value;
    const tokenAmount = parseFloat(document.getElementById('dex-liq-token').value) || 0;
    const qwdAmount = parseFloat(document.getElementById('dex-liq-qwd').value) || 0;
    if (!tokenAddress) { setAlert('dex-liq-alert', 'Enter token address', true); return; }
    setAlert('dex-liq-alert', '');
    try {
        const data = await api('/api/dex/execute', {
            method: 'POST',
            headers: {'Content-Type': 'application/json'},
            body: JSON.stringify({tokenAddress, operation, tokenAmount, qwdAmount, usePrimaryEncryption: true})
        });
        setAlert('dex-liq-alert', 'DEX operation completed! Hash: ' + data.txHash, false);
    } catch(e) {
        setAlert('dex-liq-alert', e.message, true);
    }
}

// --- Tokens ---
async function createToken() {
    const name = document.getElementById('token-name').value.trim();
    const symbol = document.getElementById('token-symbol').value.trim().toUpperCase();
    if (!name) { setAlert('token-alert', 'Enter a token name', true); return; }
    if (!symbol) { setAlert('token-alert', 'Enter a token symbol', true); return; }
    if (name.length > 32) { setAlert('token-alert', 'Token name max 32 characters', true); return; }
    if (symbol.length > 10) { setAlert('token-alert', 'Token symbol max 10 characters', true); return; }
    setAlert('token-alert', 'Compiling and deploying token...', false);
    try {
        const data = await api('/api/token/create', {
            method: 'POST',
            headers: {'Content-Type': 'application/json'},
            body: JSON.stringify({name, symbol})
        });
        setAlert('token-alert', data.message, false);
        const el = document.getElementById('token-result');
        const prev = el.innerHTML;
        el.innerHTML = `<div class="card" style="margin-top:10px;background:rgba(0,212,255,0.05);border:1px solid rgba(0,212,255,0.2)">
            <div style="font-weight:600;color:#00d4ff">${escapeHtml(name)} (${escapeHtml(symbol)})</div>
            <div style="font-size:12px;color:#888;margin-top:5px">Supply: 1,000,000 | Decimals: 8</div>
            <div style="font-size:11px;color:#888;margin-top:5px;font-family:monospace">TX: ${data.txHash}</div>
            <div style="font-size:11px;color:#666;margin-top:3px">Waiting for block inclusion...</div>
        </div>` + prev;
    } catch(e) {
        setAlert('token-alert', e.message, true);
    }
}

// --- Explorer ---
async function searchExplorer() {
    const query = document.getElementById('explorer-query').value.trim();
    if (!query) return;
    const el = document.getElementById('explorer-result');
    el.innerHTML = '<div style="color:#888">Searching...</div>';
    try {
        const data = await api('/api/details?hash=' + encodeURIComponent(query));
        let html = '<div class="card" style="margin-top:15px">';
        html += `<h3>Result: ${data.type}</h3>`;
        if (data.type === 'transaction') {
            html += `<div style="color:#888;font-size:12px;margin-bottom:5px">Location: ${data.location || '-'}</div>`;
            html += `<pre style="background:rgba(0,0,0,0.3);padding:15px;border-radius:6px;overflow-x:auto;white-space:pre-wrap;font-size:12px;color:#e0e0e0">${escapeHtml(typeof data.data === 'string' ? data.data : JSON.stringify(data.data, null, 2))}</pre>`;
        } else if (data.type === 'account') {
            html += `<div class="stats-grid">`;
            html += `<div class="stat-item"><div class="stat-label">Address</div><div style="font-family:monospace;font-size:11px;word-break:break-all">${data.address || '-'}</div></div>`;
            html += `<div class="stat-item"><div class="stat-label">Balance</div><div class="stat-value">${(data.balance || 0).toFixed(8)}</div></div>`;
            html += `<div class="stat-item"><div class="stat-label">Sent</div><div class="stat-value">${data.sentCount || 0}</div></div>`;
            html += `<div class="stat-item"><div class="stat-label">Received</div><div class="stat-value">${data.receivedCount || 0}</div></div>`;
            html += `</div>`;
            if (data.transactions && data.transactions.length > 0) {
                html += `<table class="tx-table" style="margin-top:15px"><thead><tr><th>Type</th><th>Address</th><th>Amount</th><th>Height</th></tr></thead><tbody>`;
                data.transactions.forEach(tx => {
                    const isSent = tx.type === 'sent';
                    const addr = isSent ? tx.recipient : tx.sender;
                    html += `<tr><td class="${isSent ? 'tx-type-sent' : 'tx-type-received'}">${isSent ? 'Sent' : 'Received'}</td><td style="font-family:monospace;font-size:12px">${truncAddr(addr)}</td><td>${(tx.amount || 0).toFixed(8)}</td><td>${tx.height || '-'}</td></tr>`;
                });
                html += `</tbody></table>`;
            }
        } else if (data.type === 'block') {
            html += `<pre style="background:rgba(0,0,0,0.3);padding:15px;border-radius:6px;overflow-x:auto;white-space:pre-wrap;font-size:12px;color:#e0e0e0">${escapeHtml(typeof data.data === 'string' ? data.data : JSON.stringify(data.data, null, 2))}</pre>`;
        } else {
            html += `<pre style="background:rgba(0,0,0,0.3);padding:15px;border-radius:6px;overflow-x:auto;white-space:pre-wrap;font-size:12px;color:#e0e0e0">${escapeHtml(JSON.stringify(data, null, 2))}</pre>`;
        }
        html += '</div>';
        el.innerHTML = html;
    } catch(e) {
        el.innerHTML = `<div class="alert alert-error" style="margin-top:15px">${escapeHtml(e.message)}</div>`;
    }
}

function escapeHtml(str) {
    const div = document.createElement('div');
    div.textContent = str;
    return div.innerHTML;
}

// --- Settings ---
async function showMnemonic() {
    document.getElementById('user-dropdown').classList.remove('show');
    try {
        const data = await api('/api/wallet/mnemonic');
        document.getElementById('mnemonic-primary').innerHTML = '<strong>Primary:</strong><br>' + escapeHtml(data.primaryMnemonic || data.primaryError || 'N/A');
        document.getElementById('mnemonic-secondary').innerHTML = '<strong>Secondary:</strong><br>' + escapeHtml(data.secondaryMnemonic || data.secondaryError || 'N/A');
        const modal = document.getElementById('mnemonic-modal');
        modal.classList.remove('hidden');
        modal.style.display = 'flex';
    } catch(e) {
        showMessage(e.message, true);
    }
}

function closeMnemonic() {
    const modal = document.getElementById('mnemonic-modal');
    modal.classList.add('hidden');
    modal.style.display = '';
}

function showChangePassword() {
    document.getElementById('user-dropdown').classList.remove('show');
    const modal = document.getElementById('password-modal');
    modal.classList.remove('hidden');
    modal.style.display = 'flex';
    setAlert('pwd-alert', '');
}

function closeChangePassword() {
    const modal = document.getElementById('password-modal');
    modal.classList.add('hidden');
    modal.style.display = '';
    document.getElementById('pwd-current').value = '';
    document.getElementById('pwd-new').value = '';
    document.getElementById('pwd-confirm').value = '';
}

async function changePassword() {
    const currentPassword = document.getElementById('pwd-current').value;
    const newPassword = document.getElementById('pwd-new').value;
    const confirmPassword = document.getElementById('pwd-confirm').value;
    if (!currentPassword || !newPassword || !confirmPassword) { setAlert('pwd-alert', 'Fill in all fields', true); return; }
    if (newPassword !== confirmPassword) { setAlert('pwd-alert', 'New passwords do not match', true); return; }
    if (newPassword.length < 6) { setAlert('pwd-alert', 'New password must be at least 6 characters', true); return; }
    try {
        await api('/api/wallet/change-password', {
            method: 'POST',
            headers: {'Content-Type': 'application/json'},
            body: JSON.stringify({currentPassword, newPassword})
        });
        setAlert('pwd-alert', 'Password changed successfully!', false);
        setTimeout(closeChangePassword, 1500);
    } catch(e) {
        setAlert('pwd-alert', e.message, true);
    }
}

// --- Handle Enter key in login ---
document.getElementById('auth-password').addEventListener('keydown', function(e) {
    if (e.key === 'Enter') login();
});
document.getElementById('explorer-query').addEventListener('keydown', function(e) {
    if (e.key === 'Enter') searchExplorer();
});

// --- Init ---
checkSession();

// --- Click actions (CSP: script-src 'self' forbids inline on*= handlers) ---
// Only the actions listed here can be triggered by a data-action attribute.
const CLICK_ACTIONS = {
    changePassword: changePassword,
    closeChangePassword: closeChangePassword,
    closeMnemonic: closeMnemonic,
    copyAddress: copyAddress,
    createToken: createToken,
    executeDex: executeDex,
    executeStaking: executeStaking,
    loadDexInfo: loadDexInfo,
    loadHistory: loadHistory,
    loadTokens: loadTokens,
    login: login,
    logout: logout,
    register: register,
    resendVerification: resendVerification,
    searchExplorer: searchExplorer,
    sendTransaction: sendTransaction,
    showChangePassword: showChangePassword,
    showMnemonic: showMnemonic,
    showTab: showTab,
    toggleUserMenu: toggleUserMenu,
    tradeDex: tradeDex
};
document.addEventListener('click', function(e) {
    const el = e.target.closest('[data-action]');
    if (!el) return;
    const fn = CLICK_ACTIONS[el.dataset.action];
    if (fn) fn(el.dataset.arg);
});
