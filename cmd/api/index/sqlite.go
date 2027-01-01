package index

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
	"syscall"

	_ "github.com/mattn/go-sqlite3"
)

const schemaVersion = "2"

const schema = `
CREATE TABLE IF NOT EXISTS meta (k TEXT PRIMARY KEY, v BLOB NOT NULL);
CREATE TABLE IF NOT EXISTS blocks (
  height INTEGER PRIMARY KEY, hash BLOB NOT NULL, parent BLOB NOT NULL,
  time INTEGER NOT NULL, producer BLOB NOT NULL, txhashes BLOB NOT NULL,
  reward_per_mille INTEGER NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS attestations (
  height INTEGER NOT NULL, account INTEGER NOT NULL, PRIMARY KEY (height, account));
CREATE TABLE IF NOT EXISTS txs (
  ord INTEGER PRIMARY KEY, hash BLOB NOT NULL UNIQUE, height INTEGER NOT NULL, idx INTEGER NOT NULL,
  sender BLOB NOT NULL, recipient BLOB NOT NULL, amount INTEGER NOT NULL, fee INTEGER NOT NULL,
  kind TEXT NOT NULL, state TEXT NOT NULL, credit_height INTEGER NOT NULL, decided_at INTEGER NOT NULL,
  names BLOB, pool TEXT NOT NULL, raw BLOB NOT NULL);
CREATE INDEX IF NOT EXISTS txs_sender ON txs (sender, ord);
CREATE INDEX IF NOT EXISTS txs_recipient ON txs (recipient, ord);
CREATE INDEX IF NOT EXISTS txs_names ON txs (names) WHERE names IS NOT NULL;
CREATE INDEX IF NOT EXISTS txs_height ON txs (height);
CREATE TABLE IF NOT EXISTS events (
  seq INTEGER PRIMARY KEY AUTOINCREMENT, type TEXT NOT NULL, address BLOB NOT NULL, tx BLOB NOT NULL,
  amount INTEGER NOT NULL, height INTEGER NOT NULL, reverted INTEGER NOT NULL DEFAULT 0);
CREATE INDEX IF NOT EXISTS events_address ON events (address, seq);
CREATE INDEX IF NOT EXISTS events_height ON events (height) WHERE type = 'credit' AND reverted = 0;
CREATE TABLE IF NOT EXISTS waiting (
  tx BLOB PRIMARY KEY, reason TEXT NOT NULL, height INTEGER NOT NULL,
  due INTEGER NOT NULL, decide_by INTEGER NOT NULL, seq INTEGER NOT NULL DEFAULT -1);
CREATE INDEX IF NOT EXISTS waiting_due ON waiting (due) WHERE due > 0;
CREATE INDEX IF NOT EXISTS waiting_decide ON waiting (decide_by) WHERE decide_by > 0;
`

type sqliteStore struct {
	db   *sql.DB
	lock *os.File
}

// OpenSQLite opens (creating it if absent) the index at path. A second
// process on the same file gets ErrLocked.
func OpenSQLite(path string) (Store, error) {
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		return nil, fmt.Errorf("%w: %s", ErrLocked, path)
	}
	db, err := sql.Open("sqlite3", "file:"+path+"?_journal_mode=WAL&_synchronous=NORMAL&_busy_timeout=5000")
	if err == nil {
		_, err = db.Exec(schema)
	}
	if err == nil {
		var v string
		switch e := db.QueryRow(`SELECT v FROM meta WHERE k = 'schema'`).Scan(&v); {
		case e == sql.ErrNoRows:
			_, err = db.Exec(`INSERT INTO meta (k, v) VALUES ('schema', ?), ('indexed', '-1')`, schemaVersion)
		case e != nil:
			err = e
		case v != schemaVersion:
			err = fmt.Errorf("index %s has schema version %s, this program writes %s: start with a new index file", path, v, schemaVersion)
		}
	}
	if err == nil {
		_, err = db.Exec(secondaryIndexes)
	}
	if err != nil {
		if db != nil {
			db.Close()
		}
		lock.Close()
		return nil, err
	}
	return &sqliteStore{db: db, lock: lock}, nil
}

func (s *sqliteStore) Close() error {
	err := s.db.Close()
	s.lock.Close() // releases the flock
	return err
}

func (s *sqliteStore) metaValue(q interface {
	QueryRow(string, ...any) *sql.Row
}, k string) ([]byte, bool, error) {
	var v []byte
	err := q.QueryRow(`SELECT v FROM meta WHERE k = ?`, k).Scan(&v)
	if err == sql.ErrNoRows {
		return nil, false, nil
	}
	return v, err == nil, err
}

func (s *sqliteStore) Meta() (tag [32]byte, id string, indexed int64, err error) {
	indexed = -1
	t, _, err := s.metaValue(s.db, "chain_tag")
	if err != nil {
		return
	}
	copy(tag[:], t)
	i, _, err := s.metaValue(s.db, "index_id")
	if err != nil {
		return
	}
	id = string(i)
	h, _, err := s.metaValue(s.db, "indexed")
	if err != nil {
		return
	}
	_, err = fmt.Sscan(string(h), &indexed)
	return
}

func (s *sqliteStore) Pin(tag [32]byte) error {
	have, found, err := s.metaValue(s.db, "chain_tag")
	if err != nil {
		return err
	}
	if found {
		if [32]byte(have) != tag {
			return fmt.Errorf("%w: it was built for chain tag %x, the node answers %x", ErrOtherChain, have, tag[:])
		}
		return nil
	}
	id := make([]byte, 8)
	if _, err := rand.Read(id); err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO meta (k, v) VALUES ('chain_tag', ?), ('index_id', ?)`, tag[:], []byte(hex.EncodeToString(id)))
	return err
}

func (s *sqliteStore) BlockHash(height int64) (h [32]byte, found bool, err error) {
	var b []byte
	err = s.db.QueryRow(`SELECT hash FROM blocks WHERE height = ?`, height).Scan(&b)
	if err == sql.ErrNoRows {
		return h, false, nil
	}
	copy(h[:], b)
	return h, err == nil, err
}

func (s *sqliteStore) Block(height int64) (BlockRow, bool, error) {
	var hash, parent, producer, txh []byte
	r := BlockRow{Height: height}
	err := s.db.QueryRow(`SELECT hash, parent, time, producer, txhashes, reward_per_mille FROM blocks WHERE height = ?`, height).
		Scan(&hash, &parent, &r.Time, &producer, &txh, &r.RewardPerMille)
	if err == sql.ErrNoRows {
		return r, false, nil
	}
	if err != nil {
		return r, false, err
	}
	copy(r.Hash[:], hash)
	copy(r.Parent[:], parent)
	copy(r.Producer[:], producer)
	for i := 0; i+32 <= len(txh); i += 32 {
		r.TxHashes = append(r.TxHashes, [32]byte(txh[i:i+32]))
	}
	return r, true, nil
}

const txCols = `hash, height, idx, sender, recipient, amount, fee, kind, state, credit_height, decided_at, names, pool, raw`

type scanner interface{ Scan(...any) error }

func scanTx(sc scanner, extra ...any) (TxRow, error) {
	var r TxRow
	var hash, sender, recipient, names []byte
	var kind, state string
	dst := append([]any{&hash, &r.Height, &r.Index, &sender, &recipient, &r.Amount, &r.Fee, &kind, &state,
		&r.CreditHeight, &r.DecidedAt, &names, &r.Pool, &r.Raw}, extra...)
	if err := sc.Scan(dst...); err != nil {
		return r, err
	}
	copy(r.Hash[:], hash)
	copy(r.Sender[:], sender)
	copy(r.Recipient[:], recipient)
	copy(r.Names[:], names)
	r.Kind, r.State = Kind(kind), State(state)
	return r, nil
}

func (s *sqliteStore) Tx(hash [32]byte) (TxRow, bool, error) {
	r, err := scanTx(s.db.QueryRow(`SELECT `+txCols+` FROM txs WHERE hash = ?`, hash[:]))
	if err == sql.ErrNoRows {
		return r, false, nil
	}
	return r, err == nil, err
}

// ordOf orders transactions by block and position; +1 keeps 0 free for "from
// the newest" in History's cursor.
func ordOf(height int64, index int) int64 { return height<<16 | int64(index) + 1 }

func (s *sqliteStore) History(addr [20]byte, before int64, limit int) ([]TxRow, int64, error) {
	if before <= 0 {
		before = 1 << 62
	}
	rows, err := s.db.Query(`SELECT `+txCols+`, ord FROM txs WHERE sender = ?1 AND ord < ?2
		UNION SELECT `+txCols+`, ord FROM txs WHERE recipient = ?1 AND ord < ?2
		ORDER BY ord DESC LIMIT ?3`, addr[:], before, limit+1)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []TxRow
	var ords []int64
	for rows.Next() {
		var ord int64
		r, err := scanTx(rows, &ord)
		if err != nil {
			return nil, 0, err
		}
		out, ords = append(out, r), append(ords, ord)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if len(out) > limit {
		return out[:limit], ords[limit-1], nil
	}
	return out, 0, nil
}

func (s *sqliteStore) Events(addrs [][20]byte, afterSeq int64, limit int) ([]Event, error) {
	if len(addrs) == 0 {
		return nil, nil
	}
	args := make([]any, 0, len(addrs)+2)
	for i := range addrs {
		args = append(args, addrs[i][:])
	}
	args = append(args, afterSeq, limit)
	q := `SELECT seq, type, address, tx, amount, height, reverted FROM events WHERE address IN (?` +
		strings.Repeat(",?", len(addrs)-1) + `) AND seq > ? ORDER BY seq LIMIT ?`
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Event
	for rows.Next() {
		var e Event
		var a, tx []byte
		var reverted int
		if err := rows.Scan(&e.Seq, &e.Type, &a, &tx, &e.Amount, &e.Height, &reverted); err != nil {
			return nil, err
		}
		e.Reverted = reverted != 0 && e.Type == EventCredit
		copy(e.Address[:], a)
		copy(e.TxHash[:], tx)
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *sqliteStore) waitingRows(q string, args ...any) ([]Waiting, error) {
	rows, err := s.db.Query(`SELECT tx, reason, height, due, decide_by, seq FROM waiting `+q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Waiting
	for rows.Next() {
		var w Waiting
		var tx []byte
		if err := rows.Scan(&tx, &w.Reason, &w.Height, &w.DueHeight, &w.DecideBy, &w.Seq); err != nil {
			return nil, err
		}
		copy(w.TxHash[:], tx)
		out = append(out, w)
	}
	return out, rows.Err()
}

func (s *sqliteStore) WaitingDue(height int64, limit int) ([]Waiting, error) {
	return s.waitingRows(`WHERE (due > 0 AND due <= ?1) OR (decide_by > 0 AND decide_by <= ?1) ORDER BY tx LIMIT ?2`, height, limit)
}

func (s *sqliteStore) WaitingNamedBy(txHash [32]byte) (Waiting, bool, error) {
	w, err := s.waitingRows(`WHERE tx = ?`, txHash[:])
	if err != nil || len(w) == 0 {
		return Waiting{}, false, err
	}
	return w[0], true, nil
}

func (s *sqliteStore) WaitingAfter(txHash [32]byte, limit int) ([]Waiting, error) {
	if txHash == ([32]byte{}) {
		return s.waitingRows(`ORDER BY tx LIMIT ?`, limit)
	}
	return s.waitingRows(`WHERE tx > ? ORDER BY tx LIMIT ?`, txHash[:], limit)
}

func (s *sqliteStore) ApprovalsNaming(txHash [32]byte) (int64, bool, error) {
	var h sql.NullInt64
	err := s.db.QueryRow(`SELECT MAX(height) FROM txs WHERE names = ? AND kind = ?`, txHash[:], string(KindApproval)).Scan(&h)
	return h.Int64, h.Valid, err
}

func namesArg(n [32]byte) any {
	if n == ([32]byte{}) {
		return nil
	}
	return n[:]
}

func setWaiting(tx *sql.Tx, w Waiting) error {
	_, err := tx.Exec(`INSERT INTO waiting (tx, reason, height, due, decide_by, seq) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (tx) DO UPDATE SET reason = excluded.reason, due = excluded.due, decide_by = excluded.decide_by, seq = excluded.seq`,
		w.TxHash[:], w.Reason, w.Height, w.DueHeight, w.DecideBy, w.Seq)
	return err
}

func (s *sqliteStore) Apply(c Change) (err error) {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			tx.Rollback()
		}
	}()
	var indexed int64
	v, _, err := s.metaValue(tx, "indexed")
	if err != nil {
		return err
	}
	fmt.Sscan(string(v), &indexed)
	if c.Block.Height != indexed+1 {
		return fmt.Errorf("block %d does not follow the indexed height %d", c.Block.Height, indexed)
	}
	hashes := make([]byte, 0, 32*len(c.Block.TxHashes))
	for i := range c.Block.TxHashes {
		hashes = append(hashes, c.Block.TxHashes[i][:]...)
	}
	b := c.Block
	if _, err = tx.Exec(`INSERT INTO blocks (height, hash, parent, time, producer, txhashes, reward_per_mille) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		b.Height, b.Hash[:], b.Parent[:], b.Time, b.Producer[:], hashes, b.RewardPerMille); err != nil {
		return err
	}
	for _, id := range c.Attesters {
		if _, err = tx.Exec(`INSERT OR IGNORE INTO attestations (height, account) VALUES (?, ?)`, b.Height, id); err != nil {
			return err
		}
	}
	for i := range c.Txs {
		r := &c.Txs[i]
		if _, err = tx.Exec(`INSERT INTO txs (ord, `+txCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			ordOf(r.Height, r.Index), r.Hash[:], r.Height, r.Index, r.Sender[:], r.Recipient[:], r.Amount, r.Fee,
			string(r.Kind), string(r.State), r.CreditHeight, r.DecidedAt, namesArg(r.Names), r.Pool, r.Raw); err != nil {
			return fmt.Errorf("transaction %x: %w", r.Hash[:4], err)
		}
	}
	for i := range c.UpdateTx {
		r := &c.UpdateTx[i]
		res, e := tx.Exec(`UPDATE txs SET state = ?, credit_height = ?, decided_at = ?, pool = ? WHERE hash = ?`,
			string(r.State), r.CreditHeight, r.DecidedAt, r.Pool, r.Hash[:])
		if e != nil {
			return e
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return fmt.Errorf("update of unknown transaction %x", r.Hash[:4])
		}
	}
	for i := range c.Credits {
		e := &c.Credits[i]
		if _, err = tx.Exec(`INSERT INTO events (type, address, tx, amount, height) VALUES (?, ?, ?, ?, ?)`,
			EventCredit, e.Address[:], e.TxHash[:], e.Amount, e.Height); err != nil {
			return err
		}
	}
	for _, h := range c.ClearWaiting {
		if _, err = tx.Exec(`DELETE FROM waiting WHERE tx = ?`, h[:]); err != nil {
			return err
		}
	}
	for _, w := range c.SetWaiting {
		if err = setWaiting(tx, w); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(`UPDATE meta SET v = ? WHERE k = 'indexed'`, fmt.Sprint(b.Height)); err != nil {
		return err
	}
	return tx.Commit()
}

// Both heights are NOT NULL and use -1 for an absent decision. The later
// height lets both rollback statements seek directly into the removed range.
const reopenHolds = `INSERT INTO waiting (tx, reason, height, due, decide_by)
	SELECT hash, pool, height, CASE pool WHEN 'escrow' THEN ?1 + 1 ELSE 0 END, 0 FROM txs
	WHERE pool != '' AND max(credit_height, decided_at) > ?1
	ON CONFLICT (tx) DO NOTHING`

const resetHolds = `UPDATE txs SET state = 'held', credit_height = -1, decided_at = -1
	WHERE pool != '' AND max(credit_height, decided_at) > ?1`

func (s *sqliteStore) Rollback(to int64) (err error) {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			tx.Rollback()
		}
	}()
	stmts := []struct {
		q    string
		args []any
	}{
		// Every live credit above the target gets its revert.
		{`INSERT INTO events (type, address, tx, amount, height)
			SELECT 'revert', address, tx, amount, height FROM events
			WHERE type = 'credit' AND reverted = 0 AND height > ? ORDER BY seq`, []any{to}},
		{`UPDATE events SET reverted = 1 WHERE type = 'credit' AND reverted = 0 AND height > ?`, []any{to}},
		{`DELETE FROM waiting WHERE height > ?`, []any{to}},
		// What a kept row's decision height rested on was read on the chain
		// that is leaving.
		{`UPDATE waiting SET seq = -1`, nil},
		{`DELETE FROM txs WHERE height > ?`, []any{to}},
		{`DELETE FROM blocks WHERE height > ?`, []any{to}},
		{`DELETE FROM attestations WHERE height > ?`, []any{to}},
		// A held transfer that stays, whose settlement or void lay above
		// the target, is open again and read at the next block.
		{reopenHolds, []any{to}},
		{resetHolds, []any{to}},
		// A credit that was not held (a deferred or plain one) cannot lie
		// above its own block, so nothing else refers above the target.
		{`UPDATE meta SET v = ? WHERE k = 'indexed'`, []any{fmt.Sprint(to)}},
	}
	for _, st := range stmts {
		if _, err = tx.Exec(st.q, st.args...); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// secondaryIndexes are created after the schema version was accepted: an index
// file of an earlier version lacks their columns.
const secondaryIndexes = `
CREATE INDEX IF NOT EXISTS blocks_producer ON blocks (producer, height);
CREATE INDEX IF NOT EXISTS attestations_account ON attestations (account, height);
CREATE INDEX IF NOT EXISTS txs_hold_decision ON txs (max(credit_height, decided_at)) WHERE pool != '';
`

func producerID(p []byte) (int, bool) {
	if len(p) != 20 {
		return 0, false
	}
	for _, x := range p[2:] {
		if x != 0 {
			return 0, false
		}
	}
	id := int(p[0])<<8 | int(p[1])
	return id, id >= 1 && id <= 255
}

func (s *sqliteStore) Day() (d DayStats, found bool, err error) {
	tx, err := s.db.Begin()
	if err != nil {
		return d, false, err
	}
	defer tx.Rollback()
	switch err = tx.QueryRow(`SELECT height, time FROM blocks ORDER BY height DESC LIMIT 1`).Scan(&d.Height, &d.Time); {
	case errors.Is(err, sql.ErrNoRows):
		return d, false, nil
	case err != nil:
		return d, false, err
	}
	// Time grows with height, so the walk down ends at the first older block.
	var before int64
	err = tx.QueryRow(`SELECT height FROM blocks WHERE time <= ? ORDER BY height DESC LIMIT 1`, d.Time-24*60*60).Scan(&before)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return d, false, err
	}
	d.Blocks = int(d.Height - before)
	err = tx.QueryRow(`SELECT COUNT(*), COUNT(DISTINCT sender), COALESCE(SUM(fee), 0) FROM txs WHERE height > ?`, before).
		Scan(&d.Transactions, &d.Senders, &d.Fees)
	return d, err == nil, err
}

func (s *sqliteStore) Stats(window int64) (map[int]ValidatorStats, int64, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, 0, err
	}
	defer tx.Rollback()
	var indexed int64
	v, _, err := s.metaValue(tx, "indexed")
	if err != nil {
		return nil, 0, err
	}
	fmt.Sscan(string(v), &indexed)
	from := indexed - window
	if from < 0 {
		from = 0 // block 0 is the genesis block: nobody produced it
	}
	out := map[int]ValidatorStats{}
	// SQLite takes the bare column (time) from the row of MAX(height).
	rows, err := tx.Query(`SELECT producer, COUNT(*), MAX(height), time FROM blocks WHERE height > ? GROUP BY producer`, from)
	if err != nil {
		return nil, 0, err
	}
	for rows.Next() {
		var p []byte
		var st ValidatorStats
		if err := rows.Scan(&p, &st.Blocks, &st.LastBlockHeight, &st.LastBlockTime); err != nil {
			rows.Close()
			return nil, 0, err
		}
		if id, ok := producerID(p); ok {
			out[id] = st
		}
	}
	if err := rows.Close(); err != nil {
		return nil, 0, err
	}
	rows, err = tx.Query(`SELECT producer, reward_per_mille FROM (
		SELECT producer, reward_per_mille, height,
		  ROW_NUMBER() OVER (PARTITION BY producer ORDER BY height DESC) AS rn
		FROM blocks WHERE height > ?) WHERE rn <= ? ORDER BY producer, height DESC`, from, ShareSample)
	if err != nil {
		return nil, 0, err
	}
	for rows.Next() {
		var p []byte
		var share int
		if err := rows.Scan(&p, &share); err != nil {
			rows.Close()
			return nil, 0, err
		}
		id, ok := producerID(p)
		if !ok {
			continue
		}
		st := out[id]
		if st.ShareBlocks == 0 {
			st.ShareLast, st.ShareMin, st.ShareMax = share, share, share
		}
		st.ShareBlocks++
		st.ShareMin, st.ShareMax = min(st.ShareMin, share), max(st.ShareMax, share)
		out[id] = st
	}
	if err := rows.Close(); err != nil {
		return nil, 0, err
	}
	rows, err = tx.Query(`SELECT account, COUNT(*), MAX(height) FROM attestations WHERE height > ? GROUP BY account`, from)
	if err != nil {
		return nil, 0, err
	}
	for rows.Next() {
		var id int
		var n int
		var last int64
		if err := rows.Scan(&id, &n, &last); err != nil {
			rows.Close()
			return nil, 0, err
		}
		st := out[id]
		st.Attestations, st.LastAttestationHeight = n, last
		out[id] = st
	}
	return out, indexed, rows.Close()
}
