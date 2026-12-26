package i18n

// Console strings about the external helper programs the converter runs (Tesseract,
// Calibre, 7-Zip, FileDO) and internal conversion errors.
//
// Order of the translations is always Codes[1:]: ru uk de it es fr pt ar hi bn ur zh.
func init() {
	Add("internal error while converting (details in the run log): %v",
		"внутренняя ошибка при конвертации (подробности в журнале запуска): %v",
		"внутрішня помилка під час конвертації (подробиці в журналі запуску): %v",
		"interner Fehler bei der Konvertierung (Details im Laufprotokoll): %v",
		"errore interno durante la conversione (dettagli nel registro di esecuzione): %v",
		"error interno durante la conversión (detalles en el registro de ejecución): %v",
		"erreur interne pendant la conversion (détails dans le journal d'exécution) : %v",
		"erro interno durante a conversão (detalhes no registro de execução): %v",
		"خطأ داخلي أثناء التحويل (التفاصيل في سجل التشغيل): %v",
		"रूपांतरण के दौरान आंतरिक त्रुटि (विवरण रन लॉग में): %v",
		"রূপান্তরের সময় অভ্যন্তরীণ ত্রুটি (বিস্তারিত রান লগে): %v",
		"تبدیلی کے دوران اندرونی خرابی (تفصیل رن لاگ میں): %v",
		"转换时发生内部错误（详情见运行日志）：%v")

	Add("%s did not finish within %s and was stopped (set DOCHT_TOOL_TIMEOUT_SCALE to allow more time)",
		"%s не завершился за %s и был остановлен (чтобы дать больше времени, задайте DOCHT_TOOL_TIMEOUT_SCALE)",
		"%s не завершився за %s і був зупинений (щоб дати більше часу, задайте DOCHT_TOOL_TIMEOUT_SCALE)",
		"%s wurde nicht innerhalb von %s fertig und wurde beendet (DOCHT_TOOL_TIMEOUT_SCALE setzen, um mehr Zeit zu geben)",
		"%s non ha terminato entro %s ed è stato fermato (imposta DOCHT_TOOL_TIMEOUT_SCALE per concedere più tempo)",
		"%s no terminó en %s y se detuvo (define DOCHT_TOOL_TIMEOUT_SCALE para dar más tiempo)",
		"%s ne s'est pas terminé en %s et a été arrêté (définissez DOCHT_TOOL_TIMEOUT_SCALE pour accorder plus de temps)",
		"%s não terminou em %s e foi interrompido (defina DOCHT_TOOL_TIMEOUT_SCALE para dar mais tempo)",
		"لم ينتهِ %s خلال %s فأُوقف (اضبط DOCHT_TOOL_TIMEOUT_SCALE لمنحه وقتًا أطول)",
		"%s %s में पूरा नहीं हुआ और रोक दिया गया (अधिक समय देने के लिए DOCHT_TOOL_TIMEOUT_SCALE सेट करें)",
		"%s %s-এর মধ্যে শেষ হয়নি, তাই থামানো হয়েছে (বেশি সময় দিতে DOCHT_TOOL_TIMEOUT_SCALE সেট করুন)",
		"%s %s میں مکمل نہیں ہوا اور روک دیا گیا (زیادہ وقت دینے کے لیے DOCHT_TOOL_TIMEOUT_SCALE سیٹ کریں)",
		"%s 未在 %s 内完成，已被停止（设置 DOCHT_TOOL_TIMEOUT_SCALE 可给予更多时间）")
}
