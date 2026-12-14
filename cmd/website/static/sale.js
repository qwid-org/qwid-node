// Buy QWD (SALE-8): the buyer pays from their OWN Ethereum wallet (injected
// provider, e.g. MetaMask) into the QwidSale contract. The website only tells
// this page where the contract is and, when the KYC gate is on, signs a
// voucher for the logged-in user's own QWID address. Every DOM write here uses
// textContent / createElement - never innerHTML.
(function () {
    const SALE_ABI = [
        'function quoteETH(uint256 weiAmount) view returns (uint64)',
        'function quoteUSDC(uint256 usdcAmount) view returns (uint64)',
        'function priceUsd() view returns (uint256)',
        'function minUsd() view returns (uint256)',
        'function maxUsd() view returns (uint256)',
        'function REFUND_TIMEOUT() view returns (uint256)',
        'function PROOF_GRACE() view returns (uint256)',
        'function deliveryBridge() view returns (address)',
        'function buyWithETH(bytes20 qwid, uint64 minQwd, bytes voucher) payable returns (uint256 id)',
        'function buyWithUSDC(bytes20 qwid, uint256 usdcAmount, uint64 minQwd, bytes voucher) returns (uint256 id)',
        'function purchases(uint256 id) view returns (tuple(address buyer, bytes20 qwid, uint8 asset, uint256 amountPaid, uint64 qwdAmount, uint64 createdAt, uint8 status))',
        'function refund(uint256 id)',
        'function refundDue(uint256 id) view returns (uint256)',
        'function claimRefund(uint256 id,address recipient)',
        'function cancelPurchase(uint256 id)',
        'function WITHDRAWAL_PERIOD() view returns (uint256)',
        'event Purchased(uint256 indexed id, address indexed buyer, bytes20 qwid, uint8 asset, uint256 amountPaid, uint64 qwdAmount)',
        'event Accepted(uint256 indexed id)',
        'event Confirmed(uint256 indexed id, bytes32 qwidTxHash)',
        'event Refunded(uint256 indexed id, address indexed by)',
        'error CampaignClosed()', 'error ZeroQwidAddress()', 'error StaleFeed()', 'error BadFeedAnswer()',
        'error OutsideLimits(uint256 usd)', 'error Slippage(uint64 qwd, uint64 minQwd)',
        'error SoldOut(uint64 qwd, uint64 remaining)', 'error ZeroQwd()', 'error BadStatus(uint8 status)',
        'error TooLate()', 'error TooEarly()', 'error NotBuyer()', 'error TransferFailed()',
        'error VoucherRequired()', 'error BadVoucher()', 'error VoucherExpired()', 'error VoucherUsed()',
        'error VoucherAmount()', 'error CapExceeded(uint256 bought, uint256 cap)', 'error EnforcedPause()',
        // Owner/deploy-time only (final review I3/I4); listed so a revert still decodes by name.
        'error BadFeedDecimals(uint8 decimals)', 'error RemainingTooLarge(uint64 remaining)'
    ];
    const ERC20_ABI = [
        'function allowance(address owner, address spender) view returns (uint256)',
        'function approve(address spender, uint256 amount) returns (bool)'
    ];
    const STATUS = ['None', 'Pending', 'Accepted', 'Confirmed', 'Refunded'];
    const ERROR_TEXT = {
        CampaignClosed: 'The campaign is outside its purchase period.',
        StaleFeed: 'The USD price feed for this currency is stale. Please try again later.',
        BadFeedAnswer: 'The USD price feed for this currency is unavailable.',
        OutsideLimits: 'The amount is outside the purchase limits of the sale.',
        Slippage: 'The price moved by more than 1% - get a new quote and try again.',
        SoldOut: 'Not enough QWD left on offer for this amount.',
        ZeroQwd: 'The amount is too small.',
        TooEarly: 'The requested settlement window has not opened yet.',
        TooLate: 'Too late.',
        NotBuyer: 'Only the wallet that paid can refund this purchase.',
        BadStatus: 'The purchase is no longer pending.',
        VoucherRequired: 'The sale requires KYC approval.',
        BadVoucher: 'The KYC voucher does not match this wallet - request a new one.',
        VoucherExpired: 'The KYC voucher expired - try again.',
        VoucherUsed: 'The KYC voucher was already used - try again.',
        VoucherAmount: 'The purchase is larger than the KYC voucher allows - try again.',
        CapExceeded: 'This amount exceeds the remaining campaign or wallet limit.',
        EnforcedPause: 'The sale is paused.'
    };
    const POLL_MS = 15000;
    // One Confirmed-log query covers this many blocks. The next poll continues
    // from the block after the one just scanned.
    const CONFIRMED_RANGE = 10000;

    let cfg = null;          // /api/sale/config
    let account = null;      // connected Ethereum address
    let pollTimer = null;
    let refreshRunning = false;
    let purchaseExtraKey = '';
    let purchaseExtra = {};
    let voucherKept = null;  // { key, maxUsd, voucher, expiry }: the last KYC voucher issued
    const withdrawalPeriod = 14n * 86400n;
    const refundTimeout = withdrawalPeriod + 86400n;
    // An Accepted order refunds only from refundTimeout + proofGrace (day 22):
    // its delivery may have settled before day 15 and still await confirmation.
    const proofGrace = 7n * 86400n;
    // The original Sepolia refund fixture predates PROOF_GRACE and has no delivery client.
    function legacySepoliaCheckout(config) {
        return config.chainId === 11155111 &&
            config.contract.toLowerCase() === '0x0d504e55016790bf1f1a85c1a645d88d92fd0cd4';
    }

    // The attested bridge (QwidAttestedBridge): 2 of 3 fixed attesters approve a delivery.
    const ATTESTED_ABI = ['function THRESHOLD() view returns (uint8)', 'function attester0() view returns (address)',
        'function attester1() view returns (address)', 'function attester2() view returns (address)',
        'function client() view returns (address)'];

    const $ = (id) => document.getElementById(id);

    function setSaleAlert(text, isError) {
        const el = $('sale-alert');
        el.textContent = '';
        if (!text) return;
        const div = document.createElement('div');
        div.className = 'alert ' + (isError ? 'alert-error' : 'alert-success');
        div.textContent = text;
        el.appendChild(div);
    }

    // revertOf decodes the sale contract's custom error from a failed call.
    function revertOf(e) {
        let revert = e?.revert;
        if (!revert?.name) {
            const rpcData = e?.info?.error?.data;
            const iface = new ethers.Interface(SALE_ABI);
            for (const data of [e?.data, rpcData, rpcData?.data, rpcData?.originalError?.data]) {
                if (typeof data !== 'string' || !/^0x[0-9a-f]{8,}$/i.test(data)) continue;
                try { revert = iface.parseError(data); } catch { continue; }
                if (revert) break;
            }
        }
        return revert;
    }

    function errorText(e, limits) {
        if (e && (e.code === 'ACTION_REJECTED' || (e.info && e.info.error && e.info.error.code === 4001))) return 'Cancelled in your wallet.';
        const revert = revertOf(e);
        if (revert?.name === 'OutsideLimits' && revert.args?.length) {
            const value = revert.args[0];
            const payment = 'The contract valued your payment at $' + ethers.formatUnits(value, 8) + '. ';
            if (!limits || limits.minUsd === undefined) return payment + ERROR_TEXT.OutsideLimits;
            const action = value < limits.minUsd ? 'Increase the amount' :
                value > limits.maxUsd ? 'Reduce the amount' : 'Adjust the amount';
            return payment + action + ' to stay within the purchase range of $' +
                ethers.formatUnits(limits.minUsd, 8) + ' to $' + ethers.formatUnits(limits.maxUsd, 8) + '.';
        }
        if (revert?.name) return ERROR_TEXT[revert.name] || ('The sale refused: ' + revert.name);
        const message = (e && (e.shortMessage || e.message)) || String(e);
        if (/unknown custom error|missing revert data|no data present/i.test(message)) {
            return 'The contract call failed. Your wallet did not report a specific reason.';
        }
        return message;
    }

    function fmtQwd(base) {
        return ethers.formatUnits(base, 8) + ' QWD';
    }

    // The purchase list is per session QWID address (and chain/contract), so
    // one user of this browser never sees another user's purchases.
    function storageKey(c) {
        return 'qwidSale:' + c.chainId + ':' + c.contract.toLowerCase() + ':' + c.historyKey;
    }

    function storedIds(c) {
        try {
            const v = JSON.parse(localStorage.getItem(storageKey(c)) || '[]');
            return Array.isArray(v) ? v.filter((x) => /^[0-9]+$/.test(String(x))).map(String) : [];
        } catch (e) {
            return [];
        }
    }

    function rememberId(c, id, block) {
        const ids = storedIds(c);
        if (!ids.includes(id)) ids.push(id);
        try {
            localStorage.setItem(storageKey(c), JSON.stringify(ids));
        } catch (e) {
            return false;
        }
        if (block != null) rememberPurchaseBlock(c, id, block);
        return true;
    }

    // The id list stays a JSON array of decimal ids. The purchase block and
    // the Confirmed transaction hash sit under their own key, so a page that
    // only knows the list still reads it.
    function extraKey(c) {
        return storageKey(c) + ':extra';
    }

    function purchaseExtraOf(c) {
        const k = extraKey(c);
        if (k !== purchaseExtraKey) {
            purchaseExtraKey = k;
            purchaseExtra = {};
            try {
                const v = JSON.parse(localStorage.getItem(k) || '{}');
                if (v && typeof v === 'object' && !Array.isArray(v)) purchaseExtra = v;
            } catch (e) { /* an unreadable record is an empty cache */ }
        }
        return purchaseExtra;
    }

    function storePurchaseExtra(c) {
        try {
            localStorage.setItem(extraKey(c), JSON.stringify(purchaseExtraOf(c)));
        } catch (e) { /* the id list is the record the page must keep */ }
    }

    function rememberPurchaseBlock(c, id, block) {
        const n = Number(block);
        if (!Number.isInteger(n) || n < 0) return;
        const extra = purchaseExtraOf(c);
        const cur = extra[id] && typeof extra[id] === 'object' ? extra[id] : {};
        cur.block = n;
        extra[id] = cur;
        storePurchaseExtra(c);
    }

    function rememberConfirmedHash(c, id, hash) {
        if (typeof hash !== 'string' || !/^[0-9a-fA-F]{64}$/.test(hash)) return;
        const extra = purchaseExtraOf(c);
        const cur = extra[id] && typeof extra[id] === 'object' ? extra[id] : {};
        cur.hash = hash.toLowerCase();
        extra[id] = cur;
        storePurchaseExtra(c);
    }

    function confirmedHashOf(c, id) {
        const cur = purchaseExtraOf(c)[id];
        const hash = cur && cur.hash;
        return typeof hash === 'string' && /^[0-9a-fA-F]{64}$/.test(hash) ? hash : '';
    }

    function confirmedFromBlock(c, id) {
        const cur = purchaseExtraOf(c)[id];
        const block = cur && cur.block;
        const stored = Number.isInteger(block) && block >= 0 ? block : 0;
        const deploy = Number(c && c.deployBlock);
        const fromDeploy = Number.isInteger(deploy) && deploy >= 0 ? deploy : 0;
        let from = Math.max(fromDeploy, stored);
        const next = cur && cur.next;
        if (Number.isInteger(next) && next > from) from = next;
        return from;
    }

    function rememberConfirmedNext(c, id, next) {
        const n = Number(next);
        if (!Number.isInteger(n) || n < 0) return;
        const extra = purchaseExtraOf(c);
        const cur = extra[id] && typeof extra[id] === 'object' ? extra[id] : {};
        cur.next = n;
        extra[id] = cur;
        storePurchaseExtra(c);
    }

    // Blocks one Confirmed-log query covers, per purchase. A query refused
    // while a one-block query at its first block is served was too wide: the
    // span halves for the next poll, down to one block, and stays at the size
    // the provider served, never the refused size again. A refusal the
    // one-block query shares is the provider down or rate-limiting: the span
    // stays and the caller backs off.
    const confirmedSpan = {};

    // scanConfirmed reads the next window of purchase id's Confirmed logs, from
    // confirmedFromBlock, at most its span, never past latest. The cursor moves
    // past a window wholly below the head only: the event exists, so an empty
    // window ending at the head means the provider's logs lag. It returns
    // only after a query the provider answered, so the caller resets its
    // back-off only then: a refused range whose one-block probe is served
    // shrinks the span and returns no events; any other failure throws, for
    // the caller's back-off.
    async function scanConfirmed(c, id, latestBlock, query) {
        const latest = await latestBlock();
        const from = confirmedFromBlock(c, id);
        if (from > latest) return [];
        const span = confirmedSpan[id] || CONFIRMED_RANGE;
        const to = Math.min(from + span - 1, latest);
        let evs;
        try {
            evs = await query(from, to);
        } catch (e) {
            if (to === from) throw e;
            try {
                await query(from, from);
            } catch (e2) {
                throw e;
            }
            confirmedSpan[id] = Math.floor((to - from + 1) / 2);
            return [];
        }
        if (to < latest) rememberConfirmedNext(c, id, to + 1);
        return evs;
    }

    // A failed Confirmed query for one purchase waits twice as long next time,
    // from the poll interval up to 10 minutes. A success starts again at the poll.
    const confirmedWait = {};

    function confirmedBackedOff(id) {
        const b = confirmedWait[id];
        return !!(b && Date.now() < b.until);
    }

    function confirmedBackoffFail(id) {
        const prev = confirmedWait[id] ? confirmedWait[id].ms : POLL_MS;
        const ms = Math.min(prev * 2, 10 * 60 * 1000);
        confirmedWait[id] = { ms: ms, until: Date.now() + ms };
    }

    function confirmedBackoffReset(id) {
        delete confirmedWait[id];
    }

    // loadConfig asks the server again, every time: the logged-in user can
    // change without a page reload (logout, another login), and the config
    // scopes the locally stored purchase IDs.
    async function loadConfig() {
        let res, data;
        try {
            res = await fetch('/api/sale/config');
            data = await res.json();
        } catch (e) {
            res = null;
        }
        if (!res || !res.ok) {
            cfg = null;
            clearRecipient();
            $('sale-gate').textContent = '';
            $('sale-purchases').textContent = '';
            throw new Error((data && data.error) || 'The QWD sale is not available');
        }
        if (!cfg || storageKey(cfg) !== storageKey(data)) clearRecipient();
        cfg = data;
        $('sale-refund-terms').textContent = legacySepoliaCheckout(cfg)
            ? 'This Sepolia checkout tests purchases and refunds. QWD cannot be delivered. You can refund a pending or accepted purchase from day 15.'
            : 'A pending order can be refunded from day 15. If the seller accepts your order, you can refund it from day 22 if delivery is still unconfirmed.';
        $('sale-gate').textContent = cfg.gateOn
            ? 'This sale requires KYC approval of your account. Each KYC voucher is charged to your purchase budget (the amount plus 2%) even if you do not complete the purchase; a retry from this page (same wallet and recipient, an amount the voucher covers) reuses it while it has more than 5 minutes left; a reload or a second tab asks for a new voucher, which is charged again.'
            : '';
        return cfg;
    }

    function injected() {
        if (!window.ethereum) throw new Error('No Ethereum wallet found - install a browser wallet such as MetaMask.');
        return window.ethereum;
    }

    async function ensureChain() {
        const eth = injected();
        const want = '0x' + Number(cfg.chainId).toString(16);
        const have = await eth.request({ method: 'eth_chainId' });
        if (String(have).toLowerCase() === want) return;
        try {
            await eth.request({ method: 'wallet_switchEthereumChain', params: [{ chainId: want }] });
        } catch (e) {
            if (e && e.code === 4902) throw new Error('Add the network with chain id ' + cfg.chainId + ' to your wallet first.');
            throw e;
        }
    }

    // A fresh provider after any network switch (ethers refuses a provider whose network changed).
    function provider() {
        return new ethers.BrowserProvider(injected());
    }

    function saleContract(runner) {
        return new ethers.Contract(cfg.contract, SALE_ABI, runner);
    }

    async function connect() {
        setSaleAlert('');
        try {
            await loadConfig();
            const accounts = await injected().request({ method: 'eth_requestAccounts' });
            await ensureChain();
            account = ethers.getAddress(accounts[0]);
            $('sale-account').textContent = 'Connected: ' + account;

            refreshAll();
        } catch (e) {
            setSaleAlert(errorText(e), true);
        }
    }

    function readAmount() {
        const asset = $('sale-asset').value;
        const raw = $('sale-amount').value.trim();
        if (!raw) throw new Error('Enter an amount');
        const amount = asset === 'USDC' ? ethers.parseUnits(raw, 6) : ethers.parseEther(raw);
        if (amount <= 0n) throw new Error('Enter a positive amount');
        return { asset, amount };
    }

    async function quote() {
        if (!account) throw new Error('Connect your wallet first');
        await ensureChain();
        const { asset, amount } = readAmount();
        const sale = saleContract(provider());
        if (await sale.WITHDRAWAL_PERIOD() !== withdrawalPeriod || await sale.REFUND_TIMEOUT() !== refundTimeout ||
            (!legacySepoliaCheckout(cfg) && await sale.PROOF_GRACE() !== proofGrace)) {
            throw new Error('Unsupported sale contract.');
        }
        const trust = await attestedTerms(sale);
        // The limits are read from the contract at every quote. A failed read
        // blocks nothing: the contract judges the limits at the purchase.
        const [qwd, limits] = await Promise.all([
            asset === 'USDC' ? sale.quoteUSDC(amount) : sale.quoteETH(amount),
            Promise.all([sale.minUsd(), sale.maxUsd(), sale.priceUsd()]).catch(() => null)
        ]);
        const receive = 'You receive about ' + fmtQwd(qwd) + ' (at least ' + fmtQwd(qwd * 99n / 100n) + ').';
        if (!limits) {
            $('sale-quote').textContent = receive + ' The purchase limits could not be read; the sale contract checks them when you buy.' + trust;
            return { asset, amount, qwd, sale };
        }
        const [minUsd, maxUsd, price] = limits;
        if (maxUsd === 0n) throw new Error('Purchases are closed.');
        $('sale-quote').textContent = receive + ' Purchase limits: $' + ethers.formatUnits(minUsd, 8) + ' to $' +
            ethers.formatUnits(maxUsd, 8) + '.' + trust;
        // The contract refuses an order outside its limits (OutsideLimits)
        // only after the checkout charged a KYC voucher and a USDC order paid
        // for its approve: refuse it here, before buy() asks for either.
        // qwd is the contract's own quote of this order (for ETH through its
        // ETH/USD feed), floor(usd x 1e8 / price), so the order is worth at
        // least qwd x price / 1e8 and less than (qwd + 1) x price / 1e8; only
        // an order surely outside is refused, the contract decides the rest.
        const range = ' to stay within the purchase range of $' + ethers.formatUnits(minUsd, 8) + ' to $' +
            ethers.formatUnits(maxUsd, 8) + '.';
        if ((qwd + 1n) * price <= minUsd * 100000000n) throw new Error('Increase the amount' + range);
        if (qwd * price > maxUsd * 100000000n) throw new Error('Reduce the amount' + range);
        return { asset, amount, qwd, sale, minUsd, maxUsd };
    }

    async function onQuote() {
        setSaleAlert('');
        try { await quote(); } catch (e) { setSaleAlert(errorText(e), true); }
    }

    // Allow a 2% movement in either USD feed between quote and purchase.
    async function voucherMaxUsd(qwd, sale) {
        const price = await sale.priceUsd();
        const usd = ((qwd + 1n) * price + 99999999n) / 100000000n;
        return usd * 102n / 100n + 1n;
    }

    const walletOrigin = 'http://127.0.0.1:8080';
    let signingWindow = null;
    let signedRecipient = null;

    function clearSignature() {
        if (signingWindow) signingWindow.close();
        signingWindow = null;
        signedRecipient = null;
        $('sale-proof').value = '';
        $('sale-sign-status').textContent = '';
    }

    function signLocally() {
        let qwid;
        try {
            qwid = recipient();
            if (!account) throw new Error('Connect your Ethereum wallet first.');
        } catch (e) { setSaleAlert(errorText(e), true); return; }
        clearSignature();
        const buyer = account;
        const popup = window.open(walletOrigin + '/sale-sign.html', '_blank', 'popup,width=600,height=720');
        if (!popup) { setSaleAlert('Allow popups for the local wallet, or choose Sign using a file.', true); return; }
        signingWindow = popup;
        let request, started = false, finished = false;
        const stop = () => {
            window.removeEventListener('message', receive);
            clearInterval(timer);
            if (signingWindow === popup) signingWindow = null;
            if (!popup.closed) popup.close();
        };
        const opened = Date.now();
        const timer = setInterval(() => {
            if (signingWindow !== popup) { stop(); return; }
            if (popup.closed || (!started && Date.now() - opened > 10000) || (request && Date.now() >= request.expires * 1000)) {
                stop();
                $('sale-sign-status').textContent = started ? 'Signing cancelled or expired.' :
                    'Start the local QWID Web UI on port 8080, then retry, or sign using a file.';
            }
        }, 400);
        async function receive(event) {
            if (signingWindow !== popup || event.origin !== walletOrigin || event.source !== popup || !event.data) return;
            try {
                if (event.data.type === 'qwid-sale-ready' && !started) {
                    started = true;
                    const c = await loadConfig();
                    if (signingWindow !== popup || account !== buyer || recipient() !== qwid) return;
                    request = await postSale('challenge', {buyer, qwid});
                    if (signingWindow !== popup || account !== buyer || recipient() !== qwid) return;
                    if (request.chainId !== c.chainId || '0x'+request.contract !== c.contract.toLowerCase() ||
                        '0x'+request.recipient !== qwid || '0x'+request.buyer !== buyer.toLowerCase()) {
                        throw new Error('Sale details changed. Start signing again.');
                    }
                    popup.postMessage({type:'qwid-sale-challenge',challenge:request},walletOrigin);
                } else if (event.data.type === 'qwid-sale-signed' && request && !finished &&
                    event.data.nonce === request.nonce && account === buyer && recipient() === qwid && Date.now() < request.expires*1000) {
                    finished = true;
                    signedRecipient = {proof:event.data.proof, expires:request.expires, buyer, qwid};
                    stop();
                    $('sale-sign-status').textContent = 'Delivery address signed. Continue with Buy QWD.';
                    setSaleAlert('');
                }
            } catch (e) { stop(); setSaleAlert(errorText(e),true); }
        }
        window.addEventListener('message',receive);
        $('sale-sign-status').textContent = 'Waiting for approval in the local QWID wallet…';
    }

    function clearRecipient() {
        $('sale-qwid').value = '';
        voucherKept = null;
        clearSignature();
    }

    // A KYC voucher is charged to the account's purchase budget when it is
    // issued, used or not (R3-WEB-03): a retry after a rejected wallet prompt
    // or a failed approve uses it again (voucherKept) while it covers the
    // purchase and has 5 minutes left, instead of asking for (and paying for)
    // a new one.
    function voucherKey(c, buyer, qwid) {
        return storageKey(c) + ':' + buyer.toLowerCase() + ':' + qwid;
    }

    function keptVoucher(c, buyer, qwid, maxUsd) {
        const v = voucherKept;
        return v && v.key === voucherKey(c, buyer, qwid) && v.maxUsd >= maxUsd &&
            v.expiry - 300 > Date.now() / 1000 ? v.voucher : null;
    }

    async function postSale(path, body) {
        const res = await fetch('/api/sale/' + path, {
            method: 'POST', headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify(body)
        });
        const data = await res.json();
        if (!res.ok) throw new Error(data.error || 'Sale request failed');
        return data;
    }

    // qwidAddressHex: the 20 bytes of a QWID address a person typed, as 0x and
    // 40 hex digits - what the contract's bytes20 takes. The text form is
    // "qwd" + the version "2" + 32 characters + a 6-character bech32m checksum
    // (common/addrtext.go; no "1" separator), all lowercase or all uppercase;
    // 0x and 40 hex digits is taken as it is. Bare hex has no checksum and is
    // refused. What guards a wrong answer here is the recipient proof: the
    // buyer's own QWID wallet signs for the address the challenge names, and
    // the website checks that both keys make it - a wrong decode gets no proof.
    function qwidAddressHex(typed) {
        const t = String(typed).trim();
        if (/^0[xX][0-9a-fA-F]{40}$/.test(t)) return t.toLowerCase();
        if (/[^\x00-\x7f]/.test(t)) throw new Error('This address has a character an address cannot have: check it.');
        if (/^[0-9a-fA-F]{40}$/.test(t)) throw new Error('Write the address as qwd2… (42 characters), or put 0x in front of the 40 hex digits.');
        if (t !== t.toLowerCase() && t !== t.toUpperCase()) throw new Error('An address is all lowercase or all uppercase.');
        const s = t.toLowerCase();
        if (s.startsWith('qwdkey')) throw new Error('This is a key id (qwdkey…), not an address.');
        if (!s.startsWith('qwd') || s.length !== 42) throw new Error('Enter your external QWID address: qwd2… (42 characters).');
        const alphabet = 'qpzry9x8gf2tvdw0s3jn54khce6mua7l';
        const data = [];
        for (const ch of s.slice(3)) {
            const v = alphabet.indexOf(ch);
            if (v < 0) throw new Error('This address has a character an address cannot have: check it.');
            data.push(v);
        }
        const gen = [0x3b6a57b2, 0x26508e6d, 0x1ea119fa, 0x3d4233dd, 0x2a1462b3];
        let chk = 1;
        for (const v of [3, 3, 3, 0, 17, 23, 4].concat(data)) { // "qwd" expanded: high bits, 0, low bits
            const top = chk >>> 25;
            chk = ((chk & 0x1ffffff) << 5) ^ v;
            for (let i = 0; i < 5; i++) if ((top >>> i) & 1) chk ^= gen[i];
        }
        if ((chk >>> 0) !== 0x2bc830a3) throw new Error('This address is mistyped: its checksum does not match.');
        if (data[0] !== 10) throw new Error('This address is of another version than this page knows.'); // "2"
        let acc = 0, bits = 0, hex = '';
        for (const v of data.slice(1, 33)) {
            acc = (acc << 5) | v; bits += 5;
            while (bits >= 8) { bits -= 8; hex += ((acc >>> bits) & 0xff).toString(16).padStart(2, '0'); }
            acc &= (1 << bits) - 1;
        }
        if (bits !== 0 || acc !== 0 || hex.length !== 40) throw new Error('This address is mistyped: check it.');
        return '0x' + hex;
    }

    function recipient() {
        return qwidAddressHex($('sale-qwid').value);
    }

    async function challenge() {
        clearSignature();
        try {
            await loadConfig();
            if (!account) throw new Error('Connect your Ethereum wallet first.');
            const data = await postSale('challenge', { buyer: account, qwid: recipient() });
            $('sale-proof').value = '';
            const url = URL.createObjectURL(new Blob([JSON.stringify(data)], { type: 'application/json' }));
            const link = document.createElement('a');
            link.href = url;
            link.download = 'qwid-sale-challenge.json';
            link.click();
            setTimeout(() => URL.revokeObjectURL(url), 1000);
            setSaleAlert('Sign the downloaded challenge locally, then choose the public proof file.');
        } catch (e) { setSaleAlert(errorText(e), true); }
    }

    // purchaseIdOf reads the Purchased id from a mined receipt. tx.wait()
    // and a speed-up's replacement receipt both go through it.
    function purchaseIdOf(saleW, contract, receipt) {
        let id = null;
        if (!receipt || !receipt.logs) return null;
        for (const log of receipt.logs) {
            if (log.address.toLowerCase() !== contract.toLowerCase()) continue;
            try {
                const ev = saleW.interface.parseLog(log);
                if (ev && ev.name === 'Purchased') id = ev.args.id.toString();
            } catch (e) { /* another event */ }
        }
        return id;
    }

    async function buy() {
        setSaleAlert('');
        const btn = $('sale-buy');
        btn.disabled = true;
        let limits;
        try {
            const c = await loadConfig();
            const qwid = recipient();
            const buyer = account;
            limits = await quote();
            const { asset, amount, qwd, sale } = limits;
            const minQwd = qwd * 99n / 100n;
            const maxUsd = await voucherMaxUsd(qwd, sale);
            const signer = await provider().getSigner(buyer);
            let voucher = keptVoucher(c, buyer, qwid, maxUsd);
            if (!voucher) {
                const file = $('sale-proof').files[0];
                let proof;
                if (file && file.size <= 1048576) {
                    proof = JSON.parse(await file.text());
                } else if (signedRecipient && signedRecipient.buyer === buyer && signedRecipient.qwid === qwid &&
                           signedRecipient.expires * 1000 > Date.now()) {
                    proof = signedRecipient.proof;
                } else {
                    throw new Error('Sign the delivery address in your local QWID wallet or choose a signed proof file.');
                }
                const { PublicKeys, Signatures, Schemes } = proof;
                if (![PublicKeys, Signatures, Schemes].every(a => Array.isArray(a) && a.length === 2 && a.every(x => typeof x === 'string'))) {
                    throw new Error('Choose qwid-sale-proof.json from the local signer.');
                }
                const res = await postSale('checkout', { buyer, qwid, maxUsd: maxUsd.toString(), proof: { PublicKeys, Signatures, Schemes } });
                clearSignature();
                voucher = res.voucher;
                if (res.expiry) voucherKept = { key: voucherKey(c, buyer, qwid), maxUsd, voucher, expiry: Number(res.expiry) };
            }
            if (!cfg || storageKey(cfg) !== storageKey(c) || buyer !== account || recipient() !== qwid) throw new Error('Account or recipient changed. Download a new challenge.');
            const saleW = new ethers.Contract(c.contract, SALE_ABI, signer);
            let tx;
            if (asset === 'USDC') {
                const usdc = new ethers.Contract(c.usdc, ERC20_ABI, signer);
                const allowance = await usdc.allowance(buyer, c.contract);
                if (allowance < amount) {
                    setSaleAlert('Approve the USDC payment in your wallet...', false);
                    await (await usdc.approve(c.contract, amount)).wait();
                }
                setSaleAlert('Confirm the purchase in your wallet...', false);
                tx = await saleW.buyWithUSDC(qwid, amount, minQwd, voucher);
            } else {
                setSaleAlert('Confirm the purchase in your wallet...', false);
                tx = await saleW.buyWithETH(qwid, minQwd, voucher, { value: amount });
            }
            setSaleAlert('Waiting for the Ethereum transaction ' + tx.hash + '...', false);
            let receipt;
            try {
                receipt = await tx.wait(); // a revert throws: the voucher was not used, a retry reuses it
            } catch (e) {
                // A speed-up (same call, higher fee) rejects with the replacement's
                // mined receipt. A cancel or another transaction has no Purchased
                // log, so purchaseIdOf leaves it on the error path below.
                if (e && e.code === 'TRANSACTION_REPLACED' && e.receipt && e.receipt.status === 1) {
                    receipt = e.receipt;
                } else {
                    throw e;
                }
            }
            const id = purchaseIdOf(saleW, c.contract, receipt);
            if (id === null) throw new Error('Purchase sent (' + tx.hash + ') but its id was not found - check the status by id below.');
            voucherKept = null; // the purchase used it
            const pendingText = 'Purchase #' + id + ' is pending. You can cancel directly on Ethereum during the next 14 days.';
            setSaleAlert(pendingText, false);
            if (!rememberId(c, id, receipt.blockNumber)) {
                setSaleAlert(pendingText + ' Note the purchase number: this browser could not save it.', false);
            }
            refreshAll();
        } catch (e) {
            if (/Voucher/.test(revertOf(e)?.name || '')) voucherKept = null;
            setSaleAlert(errorText(e, limits), true);
        } finally {
            btn.disabled = false;
        }
    }

    async function refund(id, cancel) {
        setSaleAlert('');
        try {
            await ensureChain();
            const signer = await provider().getSigner();
            const sale = saleContract(signer);
            const tx = cancel ? await sale.cancelPurchase(id) : await sale.refund(id);
            setSaleAlert('Refunding purchase #' + id + '...', false);
            await tx.wait();
            setSaleAlert((await sale.refundDue(id)) === 0n ? 'Payment returned.' : 'Refund booked. Choose a receiving address to collect it.', false);
            refreshAll();
        } catch (e) {
            setSaleAlert(errorText(e), true);
        }
    }

    function showQwidTx(hash) {
        showTab('explorer');
        $('explorer-query').value = hash;
        searchExplorer();
    }

    function qwidTxLink(row, hash) {
        const a = document.createElement('a');
        a.href = '#';
        a.textContent = 'QWID transaction ' + hash;
        a.addEventListener('click', (e) => { e.preventDefault(); showQwidTx(hash); });
        row.appendChild(a);
    }

    function line(parent, text, cls) {
        const d = document.createElement('div');
        if (cls) d.className = cls;
        d.textContent = text;
        parent.appendChild(d);
        return d;
    }

    // attestedTerms names the attesters a buyer trusts when the sale's bridge is
    // the attested one. Only a bridge that answers client() (the light-client
    // QwidDeliveryBridge) goes untold; any other failed read stops the quote, so
    // nobody buys untold.
    async function attestedTerms(sale) {
        const address = await sale.deliveryBridge();
        if (legacySepoliaCheckout(cfg)) {
            if (address.toLowerCase() !== '0x42f8cd56b6e3676bbe0e1812c33d1225b8105472') {
                throw new Error('Unexpected delivery bridge for the Sepolia checkout.');
            }
            return ' Sepolia checkout only. This bridge permits refunds but cannot confirm QWD delivery.';
        }
        const bridge = new ethers.Contract(address, ATTESTED_ABI, provider());
        let threshold;
        try {
            threshold = await bridge.THRESHOLD();
        } catch (e) {
            if (e && e.code === 'CALL_EXCEPTION' && await bridge.client() !== ethers.ZeroAddress) return '';
            throw e;
        }
        const names = await Promise.all([bridge.attester0(), bridge.attester1(), bridge.attester2()]);
        return ' Delivery is confirmed when ' + threshold + ' of these 3 attesters approve it: ' + names.join(', ') +
            '. Each checks the delivery on its own QWID node; the seller holds at most one of the keys.' +
            ' Two attesters acting together could release your payment for QWD that was never delivered.';
    }

    async function renderPurchase(id, row) {
        const sale = saleContract(provider());
        const p = await sale.purchases(id);
        row.textContent = '';
        const status = Number(p.status);
        if (status === 0) {
            line(row, 'Purchase #' + id + ': not found');
            return;
        }
        const paid = Number(p.asset) === 1 ? ethers.formatUnits(p.amountPaid, 6) + ' USDC' : ethers.formatEther(p.amountPaid) + ' ETH';
        line(row, 'Purchase #' + id + ': ' + STATUS[status] + ' - ' + fmtQwd(p.qwdAmount) + ' for ' + paid, 'stat-value');
        line(row, 'QWID address: ' + ethers.hexlify(p.qwid).slice(2), 'stat-label');
        if (status === 1 || status === 2) {
            const end = BigInt(p.createdAt) + withdrawalPeriod;
            const deadline = BigInt(p.createdAt) + refundTimeout + (status === 2 && !legacySepoliaCheckout(cfg) ? proofGrace : 0n);
            const now = BigInt((await provider().getBlock('latest')).timestamp);
            const cancel = status === 1 && now < end;
            if (cancel || now >= deadline) {
                line(row, cancel ? 'Withdrawal period ends ' + new Date(Number(end) * 1000).toLocaleString() : 'Delivery confirmation deadline passed.');
                if (account && account.toLowerCase() === p.buyer.toLowerCase()) {
                    const b = document.createElement('button');
                    b.className = 'btn-danger';
                    b.textContent = cancel ? 'Cancel and recover full payment' : 'Refund full payment';
                    b.addEventListener('click', () => refund(id, cancel));
                    row.appendChild(b);
                } else { line(row, 'Connect the wallet that paid to reclaim the payment.'); }
            } else {
                line(row, 'Awaiting delivery proof. Refund available from ' + new Date(Number(deadline) * 1000).toLocaleString() + '.');
            }
        } else if (status === 3) {
            // The QWID transaction hash is kept once found. The scan starts at
            // the later of the deployment block and the purchase block, one
            // window a poll (scanConfirmed). A lookup the provider did not
            // answer backs off for this purchase; the status still shows.
            const known = confirmedHashOf(cfg, id);
            if (known) {
                qwidTxLink(row, known);
            } else if (confirmedBackedOff(id)) {
                line(row, 'Delivered on the QWID chain.');
            } else {
                let evs = [];
                try {
                    evs = await scanConfirmed(cfg, id, () => provider().getBlockNumber(),
                        (from, to) => sale.queryFilter(sale.filters.Confirmed(id), from, to));
                    confirmedBackoffReset(id);
                } catch (e) {
                    evs = [];
                    confirmedBackoffFail(id);
                }
                if (evs.length > 0) {
                    const hash = evs[evs.length - 1].args.qwidTxHash.slice(2);
                    rememberConfirmedHash(cfg, id, hash);
                    qwidTxLink(row, hash);
                } else {
                    line(row, 'Delivered on the QWID chain.');
                }
            }
        } else if (status === 4) {
            if ((await sale.refundDue(id)) === 0n) {
                line(row, 'Refund paid.');
                return;
            }
            line(row, 'Full payment available to claim: ' + paid);
            if (account && account.toLowerCase() === p.buyer.toLowerCase()) {
                const input = document.createElement('input');
                input.placeholder = 'Ethereum address to receive the refund';
                input.setAttribute('aria-label', input.placeholder);
                const button = document.createElement('button');
                button.textContent = 'Claim refund';
                button.onclick = async () => {
                    button.disabled = true;
                    try {
                        await ensureChain();
                        const recipient = ethers.getAddress(input.value.trim());
                        const tx = await saleContract(await provider().getSigner()).claimRefund(id, recipient);
                        await tx.wait();
                        await refreshAll();
                    } catch (e) { setSaleAlert(errorText(e), true); }
                    finally { button.disabled = false; }
                };
                row.append(input, button);
            }
        }
    }

    async function refreshAll() {
        if (refreshRunning) return;
        refreshRunning = true;
        try {
            const list = $('sale-purchases');
            try {
                await loadConfig();
            } catch (e) {
                return;
            }
            const ids = storedIds(cfg);
            list.textContent = '';
            if (ids.length === 0) {
                line(list, 'No purchases from this browser yet.', 'stat-label');
                return;
            }
            if (!window.ethereum) {
                line(list, 'Connect your Ethereum wallet to see the status of your purchases.', 'stat-label');
                return;
            }
            try {
                const have = await window.ethereum.request({ method: 'eth_chainId' });
                if (BigInt(have) !== BigInt(cfg.chainId)) {
                    line(list, 'Switch your wallet to chain ' + cfg.chainId + ' (Connect wallet) to see the status of your purchases.', 'stat-label');
                    return;
                }
            } catch (e) {
                line(list, errorText(e), 'stat-label');
                return;
            }
            for (const id of ids.slice().reverse()) {
                const row = document.createElement('div');
                row.className = 'stat-item';
                list.appendChild(row);
                try { await renderPurchase(id, row); } catch (e) { row.textContent = 'Purchase #' + id + ': ' + errorText(e); }
            }
        } finally {
            refreshRunning = false;
        }
    }

    async function track() {
        setSaleAlert('');
        const v = $('sale-track-id').value.trim();
        if (!/^[1-9][0-9]*$/.test(v)) { setSaleAlert('Enter a purchase id', true); return; }
        let c;
        try { c = await loadConfig(); } catch (e) { setSaleAlert(e.message, true); return; }
        if (!rememberId(c, v)) {
            setSaleAlert('Note the purchase number: this browser could not save it.', true);
            return;
        }
        $('sale-track-id').value = '';
        refreshAll();
    }

    async function open() {
        setSaleAlert('');
        try {
            await loadConfig();
        } catch (e) {
            setSaleAlert(e.message, true);
            return;
        }
        refreshAll(); // reloads the config itself, like every poll
        if (pollTimer) clearInterval(pollTimer);
        pollTimer = setInterval(() => {
            if ($('panel-buy').classList.contains('active')) refreshAll();
            else { clearInterval(pollTimer); pollTimer = null; }
        }, POLL_MS);
    }

    // The Buy QWD tab: the page's showTab() does not know it, so switch here.
    // showTab() of any other tab deactivates every .tab and .panel, this one included.
    $('tab-buy').addEventListener('click', () => {
        document.querySelectorAll('.panel').forEach((p) => p.classList.remove('active'));
        document.querySelectorAll('.tab').forEach((t) => t.classList.remove('active'));
        $('panel-buy').classList.add('active');
        $('tab-buy').classList.add('active');
        open();
    });

    $('sale-qwid').addEventListener('input',clearSignature);
    const ACTIONS = { connect: connect, sign: signLocally, challenge: challenge, quote: onQuote, buy: buy, track: track };
    document.addEventListener('click', (e) => {
        const el = e.target.closest('[data-sale]');
        if (!el) return;
        const fn = ACTIONS[el.dataset.sale];
        if (fn) fn();
    });
    if (window.ethereum && window.ethereum.on) {
        window.ethereum.on('accountsChanged', (accs) => {
            clearSignature();
            account = accs && accs[0] ? ethers.getAddress(accs[0]) : null;
            $('sale-account').textContent = account ? 'Connected: ' + account : '';
            refreshAll();
        });
        window.ethereum.on('chainChanged', () => { clearSignature(); refreshAll(); });
    }

    window.QwidSale = { open: open };
})();
