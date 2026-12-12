'use strict';
(() => {
    const site = 'https://wallet.qwid.org';
    const el = id => document.getElementById(id);
    const parent = window.opener;
    let challenge;
    if (!parent || window.top !== window.self || location.origin !== 'http://127.0.0.1:8080') {
        el('status').textContent = 'Open this window from Buy QWD at wallet.qwid.org.';
        return;
    }
    window.addEventListener('message', async event => {
        if (event.origin !== site || event.source !== parent || challenge || event.data?.type !== 'qwid-sale-challenge') return;
        const c = event.data.challenge;
        if (!c || !['buyer','recipient','contract'].every(k => /^[0-9a-f]{40}$/.test(c[k])) ||
            !['qwidNetwork','nonce'].every(k => /^[0-9a-f]{64}$/.test(c[k])) ||
            !Number.isSafeInteger(c.chainId) || !Number.isSafeInteger(c.expires) || c.expires * 1000 <= Date.now()) {
            el('status').textContent = 'Invalid or expired request. Return to Buy QWD and start again.';
            return;
        }
        challenge = c;
        for (const k of ['recipient','buyer','contract','chainId','qwidNetwork']) el(k).textContent = c[k];
        el('expires').textContent = new Date(c.expires * 1000).toLocaleTimeString();
        try {
            const info = await fetch('/api/wallet/info', {cache:'no-store'});
            if (info.status !== 401 && !info.ok) throw new Error('Cannot read the local wallet session.');
            el('unlock').hidden = info.ok && (await info.json()).loaded;
            el('review').hidden = false;
            el('status').textContent = 'Check the recipient and payer before signing with your local wallet.';
        } catch (e) { el('status').textContent = e.message; }
    });
    async function post(url, body) {
        const res = await fetch(url,{method:'POST', headers:{'Content-Type':'application/json'},body:JSON.stringify(body)});
        const result = await res.json();
        if (!res.ok) {
            if (res.status === 401) el('unlock').hidden = false;
            if (res.status === 409 && result.error?.startsWith('Another session has the wallet unlocked')) {
                throw new Error('Click “Lock wallet” in the open QWID GUI or Web UI. Keep it running, then enter your password here and sign again.');
            }
            throw new Error(result.error || 'Local wallet request failed.');
        }
        return result;
    }
    el('approval').addEventListener('submit',async e => {
        e.preventDefault();
        if (!challenge || el('sign').disabled) return;
        el('sign').disabled = true;
        el('sign-result').textContent = 'Signing with the local wallet…';
        try {
            if (challenge.expires * 1000 <= Date.now()) throw new Error('Request expired. Start again in Buy QWD.');
            let proof;
            if (el('unlock').hidden) {
                proof = await post('/api/sale/sign-recipient', challenge);
            } else {
                try {
                    proof = await post('/api/sale/sign-recipient-once', {
                        walletNumber: Number(el('number').value),
                        password: el('password').value,
                        challenge
                    });
                } finally { el('password').value = ''; }
            }
            parent.postMessage({type:'qwid-sale-signed',nonce:challenge.nonce,proof},site);
            el('status').textContent = 'Signed. Return to Buy QWD.';
            el('review').hidden = true;
            // The opener closes this window after receiving the proof.
        } catch (err) {
            el('sign-result').textContent = err.message;
            el('sign-result').scrollIntoView({block:'nearest'});
        }
        finally { el('sign').disabled = false; }
    });
    el('cancel').onclick = () => window.close();
    parent.postMessage({type:'qwid-sale-ready'},site);
})();
