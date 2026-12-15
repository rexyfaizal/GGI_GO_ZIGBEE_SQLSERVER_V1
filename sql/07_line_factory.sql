/*
 Menu Location: Line dikelompokkan per Factory (GM1 / GM2 / GM3).
 Jalankan SETELAH 06_line_operator.sql. Aman dijalankan berulang (idempotent).

 Perubahan:
   1) Nama line unik PER FACTORY (sebelumnya unik global, sehingga "Line 01"
      tidak bisa ada di dua factory).
   2) Line lama yang belum punya factory dipindah ke GM1.
   3) Line 01 - Line 03 dibuat untuk GM1, GM2, GM3 jika belum ada.
*/
USE [sewingiot];
GO

-- 1) Ganti unik global (LineName) menjadi unik per (Factory, LineName)
IF EXISTS (SELECT 1 FROM sys.key_constraints
            WHERE name = N'UQ_Zigbee_LineName' AND parent_object_id = OBJECT_ID(N'dbo.Zigbee_Line'))
 ALTER TABLE dbo.Zigbee_Line DROP CONSTRAINT UQ_Zigbee_LineName;
GO

IF NOT EXISTS (SELECT 1 FROM sys.indexes
                WHERE name = N'UX_Zigbee_Line_Factory_Name' AND object_id = OBJECT_ID(N'dbo.Zigbee_Line'))
 CREATE UNIQUE INDEX UX_Zigbee_Line_Factory_Name ON dbo.Zigbee_Line (Factory, LineName);
GO

-- 2) Line lama tanpa factory -> GM1 (ubah manual jika seharusnya GM lain)
UPDATE dbo.Zigbee_Line
   SET Factory = N'GM1'
 WHERE Factory IS NULL OR LTRIM(RTRIM(Factory)) = N'';
GO

-- 3) Line standar untuk tiap factory
INSERT INTO dbo.Zigbee_Line (LineName, Factory)
SELECT l.n, f.fac
  FROM (VALUES (N'GM1'), (N'GM2'), (N'GM3')) f(fac)
 CROSS JOIN (VALUES (N'Line 01'), (N'Line 02'), (N'Line 03')) l(n)
 WHERE NOT EXISTS (SELECT 1 FROM dbo.Zigbee_Line x
                    WHERE x.Factory = f.fac AND x.LineName = l.n);
GO

PRINT N'Line per factory siap (GM1, GM2, GM3).';
GO
