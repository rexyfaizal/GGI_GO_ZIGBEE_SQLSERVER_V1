/*
 Menu Location: Tambah jenis line (OFFLINE / ASSEMBLING) di dbo.Zigbee_Line.
 Jalankan SETELAH 07_line_factory.sql. Aman dijalankan berulang (idempotent).
*/
USE [sewingiot];
GO

IF COL_LENGTH(N'dbo.Zigbee_Line', N'LineType') IS NULL
BEGIN
 ALTER TABLE dbo.Zigbee_Line ADD LineType NVARCHAR(20) NULL;
END;
GO

IF NOT EXISTS (SELECT 1 FROM sys.check_constraints
                WHERE name = N'CK_Zigbee_Line_LineType'
                  AND parent_object_id = OBJECT_ID(N'dbo.Zigbee_Line'))
BEGIN
 ALTER TABLE dbo.Zigbee_Line
   ADD CONSTRAINT CK_Zigbee_Line_LineType
   CHECK (LineType IS NULL OR LineType IN (N'OFFLINE', N'ASSEMBLING'));
END;
GO

PRINT N'Kolom LineType (OFFLINE / ASSEMBLING) siap di dbo.Zigbee_Line.';
GO
