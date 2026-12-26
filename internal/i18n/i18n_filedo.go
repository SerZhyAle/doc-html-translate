package i18n

// Plain-language error and cancel strings for FileDO operational failures
// (WINDOWS-FILE-ENGINE rule 16: never show raw FileDO English message prose).
//
// Order of the translations is always Codes[1:]: ru uk de it es fr pt ar hi bn ur zh.
func init() {
	Add("File operation stopped because a file is open in another program. Close that program, then try again.",
		"Операция с файлами остановлена: файл открыт в другой программе. Закройте эту программу и повторите попытку.",
		"Операцію з файлами зупинено: файл відкрито в іншій програмі. Закрийте цю програму та повторіть спробу.",
		"Der Dateivorgang wurde gestoppt, weil eine Datei in einem anderen Programm geöffnet ist. Schließen Sie dieses Programm und versuchen Sie es erneut.",
		"L'operazione sui file è stata interrotta perché un file è aperto in un altro programma. Chiudi quel programma e riprova.",
		"La operación de archivos se detuvo porque un archivo está abierto en otro programa. Cierra ese programa y vuelve a intentarlo.",
		"L'opération sur les fichiers s'est arrêtée car un fichier est ouvert dans un autre programme. Fermez ce programme, puis réessayez.",
		"A operação de arquivos foi interrompida porque um arquivo está aberto em outro programa. Feche esse programa e tente novamente.",
		"توقّفت عملية الملفات لأن أحد الملفات مفتوح في برنامج آخر. أغلق ذلك البرنامج ثم حاول مرة أخرى.",
		"फ़ाइल प्रक्रिया रुक गई क्योंकि एक फ़ाइल किसी अन्य प्रोग्राम में खुली है। उस प्रोग्राम को बंद करें, फिर दोबारा कोशिश करें।",
		"ফাইল অপারেশন থেমে গেছে কারণ একটি ফাইল অন্য প্রোগ্রামে খোলা আছে। সেই প্রোগ্রামটি বন্ধ করে আবার চেষ্টা করুন।",
		"فائل کا عمل رک گیا کیونکہ ایک فائل کسی دوسرے پروگرام میں کھلی ہے۔ اس پروگرام کو بند کریں، پھر دوبارہ کوشش کریں۔",
		"文件操作已停止，因为有文件正在被其他程序占用。请关闭该程序，然后重试。")

	Add("File operation was cancelled.",
		"Операция с файлами отменена.",
		"Операцію з файлами скасовано.",
		"Der Dateivorgang wurde abgebrochen.",
		"L'operazione sui file è stata annullata.",
		"La operación de archivos fue cancelada.",
		"L'opération sur les fichiers a été annulée.",
		"A operação de arquivos foi cancelada.",
		"أُلغيت عملية الملفات.",
		"फ़ाइल प्रक्रिया रद्द कर दी गई।",
		"ফাইল অপারেশন বাতিল করা হয়েছে।",
		"فائل کا عمل منسوخ کر دیا گیا۔",
		"文件操作已取消。")

	Add("File operation was refused because access was denied or the target is protected. Check permissions, then try again.",
		"Операция с файлами отклонена: доступ запрещён или цель защищена. Проверьте права доступа и повторите попытку.",
		"Операцію з файлами відхилено: доступ заборонено або ціль захищено. Перевірте права доступу та повторіть спробу.",
		"Der Dateivorgang wurde abgelehnt, weil der Zugriff verweigert wurde oder das Ziel geschützt ist. Prüfen Sie die Berechtigungen und versuchen Sie es erneut.",
		"L'operazione sui file è stata rifiutata perché l'accesso è negato o la destinazione è protetta. Controlla i permessi e riprova.",
		"La operación de archivos fue rechazada porque se denegó el acceso o el destino está protegido. Comprueba los permisos y vuelve a intentarlo.",
		"L'opération sur les fichiers a été refusée car l'accès est refusé ou la cible est protégée. Vérifiez les autorisations, puis réessayez.",
		"A operação de arquivos foi recusada porque o acesso foi negado ou o destino está protegido. Verifique as permissões e tente novamente.",
		"رُفضت عملية الملفات لأن الوصول مرفوض أو الهدف محمي. تحقّق من الأذونات ثم حاول مرة أخرى.",
		"फ़ाइल प्रक्रिया अस्वीकार कर दी गई क्योंकि पहुँच अस्वीकृत है या लक्ष्य सुरक्षित है। अनुमतियाँ जाँचें, फिर दोबारा कोशिश करें।",
		"ফাইল অপারেশন প্রত্যাখ্যান করা হয়েছে কারণ অ্যাক্সেস অস্বীকৃত বা লক্ষ্যটি সুরক্ষিত। অনুমতি যাচাই করে আবার চেষ্টা করুন।",
		"فائل کا عمل مسترد کر دیا گیا کیونکہ رسائی مسترد کر دی گئی یا ہدف محفوظ ہے۔ اجازتیں چیک کریں، پھر دوبارہ کوشش کریں۔",
		"文件操作被拒绝，因为访问被拒绝或目标受保护。请检查权限，然后重试。")

	Add("File operation could not finish because the disk or Recycle Bin is full. Free some space, then try again.",
		"Не удалось завершить операцию с файлами: диск или корзина заполнены. Освободите место и повторите попытку.",
		"Не вдалося завершити операцію з файлами: диск або кошик заповнено. Звільніть місце та повторіть спробу.",
		"Der Dateivorgang konnte nicht abgeschlossen werden, weil der Datenträger oder Papierkorb voll ist. Geben Sie Speicherplatz frei und versuchen Sie es erneut.",
		"Impossibile completare l'operazione sui file perché il disco o il Cestino è pieno. Libera dello spazio e riprova.",
		"No se pudo completar la operación de archivos porque el disco o la Papelera de reciclaje están llenos. Libera espacio y vuelve a intentarlo.",
		"L'opération sur les fichiers n'a pas pu se terminer car le disque ou la Corbeille est plein. Libérez de l'espace, puis réessayez.",
		"Não foi possível concluir a operação de arquivos porque o disco ou a Lixeira está cheia. Libere espaço e tente novamente.",
		"تعذّر إكمال عملية الملفات لأن القرص أو سلة المحذوفات ممتلئة. وفّر بعض المساحة ثم حاول مرة أخرى.",
		"फ़ाइल प्रक्रिया पूरी नहीं हो सकी क्योंकि डिस्क या रीसायकल बिन भरा है। कुछ जगह खाली करें, फिर दोबारा कोशिश करें।",
		"ফাইল অপারেশন শেষ করা যায়নি কারণ ডিস্ক বা রিসাইকেল বিন পূর্ণ। কিছু জায়গা খালি করে আবার চেষ্টা করুন।",
		"فائل کا عمل مکمل نہیں ہو سکا کیونکہ ڈسک یا ری سائیکل بن بھرا ہوا ہے۔ کچھ جگہ خالی کریں، پھر دوبارہ کوشش کریں۔",
		"文件操作无法完成，因为磁盘或回收站已满。请释放一些空间，然后重试。")

	Add("File operation could not finish because the target file or folder was not found.",
		"Не удалось завершить операцию с файлами: целевой файл или папка не найдены.",
		"Не вдалося завершити операцію з файлами: цільовий файл або теку не знайдено.",
		"Der Dateivorgang konnte nicht abgeschlossen werden, weil die Zieldatei oder der Zielordner nicht gefunden wurde.",
		"Impossibile completare l'operazione sui file perché il file o la cartella di destinazione non è stato trovato.",
		"No se pudo completar la operación de archivos porque no se encontró el archivo o la carpeta de destino.",
		"L'opération sur les fichiers n'a pas pu se terminer car le fichier ou le dossier cible est introuvable.",
		"Não foi possível concluir a operação de arquivos porque o arquivo ou pasta de destino não foi encontrado.",
		"تعذّر إكمال عملية الملفات لأن الملف أو المجلد الهدف غير موجود.",
		"फ़ाइल प्रक्रिया पूरी नहीं हो सकी क्योंकि लक्षित फ़ाइल या फ़ोल्डर नहीं मिला।",
		"ফাইল অপারেশন শেষ করা যায়নি কারণ লক্ষ্য ফাইল বা ফোল্ডার পাওয়া যায়নি।",
		"فائل کا عمل مکمل نہیں ہو سکا کیونکہ مطلوبہ فائل یا فولڈر نہیں ملا۔",
		"文件操作无法完成，因为找不到目标文件或文件夹。")

	Add("File operation stopped because the target already exists.",
		"Операция с файлами остановлена: цель уже существует.",
		"Операцію з файлами зупинено: ціль уже існує.",
		"Der Dateivorgang wurde gestoppt, weil das Ziel bereits vorhanden ist.",
		"L'operazione sui file è stata interrotta perché la destinazione esiste già.",
		"La operación de archivos se detuvo porque el destino ya existe.",
		"L'opération sur les fichiers s'est arrêtée car la cible existe déjà.",
		"A operação de arquivos foi interrompida porque o destino já existe.",
		"توقّفت عملية الملفات لأن الهدف موجود بالفعل.",
		"फ़ाइल प्रक्रिया रुक गई क्योंकि लक्ष्य पहले से मौजूद है।",
		"ফাইল অপারেশন থেমে গেছে কারণ লক্ষ্যটি আগে থেকেই রয়েছে।",
		"فائل کا عمل رک گیا کیونکہ ہدف پہلے سے موجود ہے۔",
		"文件操作已停止，因为目标已存在。")

	Add("File operation could not finish. Close any program using the files, then try again.",
		"Не удалось завершить операцию с файлами. Закройте программы, использующие файлы, и повторите попытку.",
		"Не вдалося завершити операцію з файлами. Закрийте програми, які використовують файли, та повторіть спробу.",
		"Der Dateivorgang konnte nicht abgeschlossen werden. Schließen Sie Programme, die die Dateien verwenden, und versuchen Sie es erneut.",
		"Impossibile completare l'operazione sui file. Chiudi eventuali programmi che usano i file e riprova.",
		"No se pudo completar la operación de archivos. Cierra los programas que usen los archivos y vuelve a intentarlo.",
		"L'opération sur les fichiers n'a pas pu se terminer. Fermez les programmes utilisant les fichiers, puis réessayez.",
		"Não foi possível concluir a operação de arquivos. Feche os programas que estiverem usando os arquivos e tente novamente.",
		"تعذّر إكمال عملية الملفات. أغلق أي برنامج يستخدم الملفات ثم حاول مرة أخرى.",
		"फ़ाइल प्रक्रिया पूरी नहीं हो सकी। फ़ाइलों का उपयोग करने वाले किसी भी प्रोग्राम को बंद करें, फिर दोबारा कोशिश करें।",
		"ফাইল অপারেশন শেষ করা যায়নি। ফাইলগুলো ব্যবহার করছে এমন যেকোনো প্রোগ্রাম বন্ধ করে আবার চেষ্টা করুন।",
		"فائل کا عمل مکمل نہیں ہو سکا۔ فائلوں کو استعمال کرنے والے کسی بھی پروگرام کو بند کریں، پھر دوبارہ کوشش کریں۔",
		"文件操作无法完成。请关闭正在使用这些文件的程序，然后重试。")
}
