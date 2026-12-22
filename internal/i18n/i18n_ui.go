package i18n

// Native GUI dialog strings (OpenFileDialog filter labels) that the Go launcher builds on
// Windows before calling PowerShell/WinForms.
//
// Order of the translations is always Codes[1:]: ru uk de it es fr pt ar hi bn ur zh.
func init() {
	Add("Documents, images & comics",
		"Документы, изображения и комиксы",
		"Документи, зображення та комікси",
		"Dokumente, Bilder und Comics",
		"Documenti, immagini e fumetti",
		"Documentos, imágenes y cómics",
		"Documents, images et BD",
		"Documentos, imagens e HQs",
		"المستندات والصور والقصص المصورة",
		"दस्तावेज़, चित्र और कॉमिक्स",
		"নথি, ছবি ও কমিকস",
		"دستاویزات، تصاویر اور کامکس",
		"文档、图片和漫画")

	Add("Documents",
		"Документы",
		"Документи",
		"Dokumente",
		"Documenti",
		"Documentos",
		"Documents",
		"Documentos",
		"المستندات",
		"दस्तावेज़",
		"নথি",
		"دستاویزات",
		"文档")

	Add("Images",
		"Изображения",
		"Зображення",
		"Bilder",
		"Immagini",
		"Imágenes",
		"Images",
		"Imagens",
		"الصور",
		"चित्र",
		"ছবি",
		"تصاویر",
		"图片")

	Add("Comics",
		"Комиксы",
		"Комікси",
		"Comics",
		"Fumetti",
		"Cómics",
		"BD",
		"HQs",
		"القصص المصورة",
		"कॉमिक्स",
		"কমিকস",
		"کامکس",
		"漫画")

	Add("FileDO secret files",
		"Секретные файлы FileDO",
		"Секретні файли FileDO",
		"Geheime FileDO-Dateien",
		"File segreti FileDO",
		"Archivos secretos de FileDO",
		"Fichiers secrets FileDO",
		"Arquivos secretos do FileDO",
		"ملفات FileDO السرية",
		"FileDO गोपनीय फ़ाइलें",
		"FileDO গোপন ফাইল",
		"FileDO خفیہ فائلیں",
		"FileDO 机密文件")

	Add("All files",
		"Все файлы",
		"Усі файли",
		"Alle Dateien",
		"Tutti i file",
		"Todos los archivos",
		"Tous les fichiers",
		"Todos os arquivos",
		"كل الملفات",
		"सभी फ़ाइलें",
		"সব ফাইল",
		"تمام فائلیں",
		"所有文件")

	Add("Programs (*.exe)",
		"Программы (*.exe)",
		"Програми (*.exe)",
		"Programme (*.exe)",
		"Programmi (*.exe)",
		"Programas (*.exe)",
		"Programmes (*.exe)",
		"Programas (*.exe)",
		"البرامج (*.exe)",
		"प्रोग्राम (*.exe)",
		"প্রোগ্রাম (*.exe)",
		"پروگرامز (*.exe)",
		"程序 (*.exe)")
}
