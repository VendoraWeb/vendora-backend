package model

import "go.mongodb.org/mongo-driver/bson/primitive"

// MessageRevision menyimpan isi pesan sebelum diedit agar riwayat audit tetap utuh.
// Field ini sengaja tidak diekspos ke JSON klien biasa (`json:"-"`).
type MessageRevision struct {
	Text     string             `bson:"text" json:"-"`
	EditedAt primitive.DateTime `bson:"edited_at" json:"-"`
}

// ReplyPreview menyimpan cuplikan pesan yang dibalas agar UI dapat langsung menampilkan
// konteks balasan tanpa perlu mencari ulang ke riwayat lama.
type ReplyPreview struct {
	ID         primitive.ObjectID `bson:"id" json:"id"`
	SenderID   primitive.ObjectID `bson:"sender_id" json:"sender_id"`
	SenderName string             `bson:"sender_name,omitempty" json:"sender_name,omitempty"`
	Text       string             `bson:"text" json:"text"`
	Deleted    bool               `bson:"deleted,omitempty" json:"deleted,omitempty"`
}

// ChatAttachment menyimpan metadata lampiran foto atau dokumen (PDF/DOCX/XLSX/TXT/CSV)
// yang dikirim pada ruang chat. Isi biner disimpan di koleksi `chat_media`.
type ChatAttachment struct {
	ID   string `bson:"id" json:"id"`
	Name string `bson:"name" json:"name"`
	Mime string `bson:"mime" json:"mime"`
	Size int64  `bson:"size" json:"size"`
	Kind string `bson:"kind" json:"kind"` // "image" atau "file"
}

// ChatContextCard menyimpan kartu konteks produk atau pesanan yang ditautkan ke pesan chat.
type ChatContextCard struct {
	Type  string `bson:"type" json:"type"` // "product" atau "order"
	RefID string `bson:"ref_id,omitempty" json:"ref_id,omitempty"`
	Title string `bson:"title" json:"title"`
	Meta  string `bson:"meta,omitempty" json:"meta,omitempty"`
	Image string `bson:"image,omitempty" json:"image,omitempty"`
	Link  string `bson:"link,omitempty" json:"link,omitempty"`
}

type Message struct {
	ID           primitive.ObjectID  `bson:"_id,omitempty" json:"id,omitempty"`
	Room         string              `bson:"room,omitempty" json:"room,omitempty"`                 // "group:owners", "group:community", atau "conv:<shop_id>:<buyer_id>"
	SenderID     primitive.ObjectID  `bson:"sender_id" json:"sender_id"`
	SenderName   string              `bson:"sender_name,omitempty" json:"sender_name,omitempty"`   // ditampilkan di ruang grup & sengketa 3 pihak
	SenderRole   string              `bson:"sender_role,omitempty" json:"sender_role,omitempty"`   // buyer, seller, admin, system
	ReceiverID   primitive.ObjectID  `bson:"receiver_id,omitempty" json:"receiver_id,omitempty"`   // kosong untuk grup pemilik ruko
	ShopID       primitive.ObjectID  `bson:"shop_id,omitempty" json:"shop_id,omitempty"`           // kosong untuk grup pemilik ruko
	Text         string              `bson:"text" json:"text"`
	Image        string              `bson:"image,omitempty" json:"image,omitempty"`               // ID foto di koleksi chat_media (kompatibilitas lama)
	Attachment   *ChatAttachment     `bson:"attachment,omitempty" json:"attachment,omitempty"`     // lampiran gambar atau dokumen aman
	Context      *ChatContextCard    `bson:"context,omitempty" json:"context,omitempty"`           // kartu konteks produk/pesanan
	Kind         string              `bson:"kind,omitempty" json:"kind,omitempty"`                 // "", "greeting", "system"
	ReplyTo      *primitive.ObjectID `bson:"reply_to,omitempty" json:"reply_to,omitempty"`         // ID pesan yang dibalas
	ReplyPreview *ReplyPreview       `bson:"reply_preview,omitempty" json:"reply_preview,omitempty"`
	EditedAt     *primitive.DateTime `bson:"edited_at,omitempty" json:"edited_at,omitempty"`
	EditHistory  []MessageRevision   `bson:"edit_history,omitempty" json:"-"`                      // riwayat edit untuk audit
	DeletedAt    *primitive.DateTime `bson:"deleted_at,omitempty" json:"deleted_at,omitempty"`     // penanda soft-delete
	OriginalText string              `bson:"original_text,omitempty" json:"-"`                     // teks asli sebelum soft-delete (audit)
	DisputeID    *primitive.ObjectID `bson:"dispute_id,omitempty" json:"dispute_id,omitempty"`     // terisi bila dikirim saat ada sengketa terbuka
	ReadAt       *primitive.DateTime `bson:"read_at,omitempty" json:"read_at,omitempty"`
	Auto         bool                `bson:"auto,omitempty" json:"auto,omitempty"`                 // salam otomatis toko atau pesan sistem
	CreatedAt    primitive.DateTime  `bson:"created_at" json:"created_at"`
}

// ChatMedia menyimpan foto atau dokumen yang dikirim lewat chat.
type ChatMedia struct {
	ID        primitive.ObjectID `bson:"_id,omitempty"`
	ShopID    primitive.ObjectID `bson:"shop_id,omitempty"`
	SenderID  primitive.ObjectID `bson:"sender_id"`
	FileName  string             `bson:"file_name,omitempty"`
	Mime      string             `bson:"mime"`
	Data      []byte             `bson:"data"`
	CreatedAt primitive.DateTime `bson:"created_at"`
}
