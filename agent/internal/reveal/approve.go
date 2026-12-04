package reveal

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"

	"github.com/pipilink/dbtun/agent/internal/keys"
)

// ApproveFormat — заявление об одобрении карточки, подписанное ключом клиента (keys.Approve) в браузере.
// Подписываются байты строки payload с префиксом домена «dbtun-approve/1\n» — как у файла карточки, без канонизации JSON.
const ApproveFormat = "dbtun-approve/1"

// ClientSig — подпись одобрения: payload (JSON-строка ApprovalStatement), подпись и открытый ключ (base64).
type ClientSig struct {
	Payload string `json:"payload"`
	Sig     string `json:"sig"`
	Pub     string `json:"pub"`
}

// ApprovalStatement — что подписал человек в браузере: эта карточка этого снимка, этот хеш скриптов, эта база;
// Auto — разрешено применить автоматически в окно сервера (dbtun-prep apply).
type ApprovalStatement struct {
	Format   string `json:"format"`
	KeyID    string `json:"key_id"`
	Snapshot string `json:"snapshot"`
	Card     string `json:"card"`
	Template string `json:"template"`
	SHA256   string `json:"sha256"`
	DBID     string `json:"dbid"`
	Auto     bool   `json:"auto"`
	At       string `json:"at"`
	By       string `json:"by"`
}

// SignApproval — подпись заявления ключом клиента (тесты; в работе подписывает браузер).
func SignApproval(k *keys.Key, st ApprovalStatement) (*ClientSig, error) {
	st.Format = ApproveFormat
	payload, err := json.Marshal(st)
	if err != nil {
		return nil, err
	}
	priv := k.Approve()
	sig := ed25519.Sign(priv, []byte(ApproveFormat+"\n"+string(payload)))
	return &ClientSig{Payload: string(payload), Sig: base64.StdEncoding.EncodeToString(sig),
		Pub: base64.StdEncoding.EncodeToString(priv.Public().(ed25519.PublicKey))}, nil
}

// VerifyApproval проверяет подпись одобрения ключом клиента (открытый ключ выводится из локального ключа, а не берётся
// из файла) и что заявление — ровно про эту карточку снимка: key_id, номер, шаблон, хеш скриптов, DBID.
func VerifyApproval(c *Card, snapshot string, k *keys.Key) (*ApprovalStatement, error) {
	if c.Approved == nil || c.Approved.ClientSig == nil {
		return nil, refuse("the approval is not signed with the client key: approve the card in the browser with the " +
			"client key connected and \"apply automatically\" checked")
	}
	cs := c.Approved.ClientSig
	sig, err := base64.StdEncoding.DecodeString(cs.Sig)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return nil, refuse("client signature of the approval: not a signature")
	}
	pub := k.Approve().Public().(ed25519.PublicKey)
	if !ed25519.Verify(pub, []byte(ApproveFormat+"\n"+cs.Payload), sig) {
		return nil, refuse("client signature of the approval does not match the local client key %s", k.ID())
	}
	var st ApprovalStatement
	if err := json.Unmarshal([]byte(cs.Payload), &st); err != nil {
		return nil, refuse("client signature of the approval: %v", err)
	}
	var reasons []string
	check := func(what, got, want string) {
		if got != want {
			reasons = append(reasons, fmt.Sprintf("signed approval: %s %q, the card has %q", what, got, want))
		}
	}
	check("format", st.Format, ApproveFormat)
	check("key_id", st.KeyID, k.ID())
	check("snapshot", st.Snapshot, snapshot)
	check("card", st.Card, c.Card)
	check("template", st.Template, c.Template)
	check("sha256", st.SHA256, c.SHA256)
	check("dbid", st.DBID, c.Target.DBID)
	if c.Approved.SHA256 != c.SHA256 {
		reasons = append(reasons, "the approval is for another script hash")
	}
	if len(reasons) > 0 {
		return nil, &Refusal{Reasons: reasons}
	}
	return &st, nil
}
