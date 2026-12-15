/*
 Enrichment opsional untuk summary:
 - View harian menampilkan WoNo (jika kolom sudah ada di Zigbee_OutputLog).
 API /api/v1/summary di ggi-sewing sudah query langsung + filter
 wo / line_id / nik / session_code (tidak wajib jalankan file ini).
*/
USE [sewingiot];
GO

CREATE OR ALTER VIEW dbo.vw_Zigbee_DailyOutput
AS
SELECT BusinessDateWIB AS TanggalWIB,
       Factory,
       Line,
       Proses,
       NIK,
       Nama,
       WoNo,
       SUM(QtyDelta) AS TotalPCS,
       COUNT_BIG(*) AS JumlahLaporan
  FROM dbo.Zigbee_OutputLog
 WHERE RecordStatus = 'ACCEPTED'
 GROUP BY BusinessDateWIB, Factory, Line, Proses, NIK, Nama, WoNo;
GO

PRINT N'vw_Zigbee_DailyOutput diperbarui (ikut WoNo).';
GO
