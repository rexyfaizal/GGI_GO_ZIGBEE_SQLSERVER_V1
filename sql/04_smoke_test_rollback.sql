USE [sewingiot];
GO
-- Smoke test: transaksi di-rollback. Butuh RFID yang ada di dbo.employee.
-- Sesuaikan @RFID dengan data uji (default: 0003829718 / REXY FAIZAL).
BEGIN TRANSACTION;
 BEGIN TRY
  DECLARE @rfid VARCHAR(10)='0003829718';
  IF NOT EXISTS (SELECT 1 FROM dbo.employee WHERE LTRIM(RTRIM(rfid_no))=@rfid)
     THROW 51201, 'rfid uji tidak ada di dbo.employee', 1;

  EXEC dbo.usp_Zigbee_SaveSnapshotV2 @DeviceIEEE='0xabcdef1234567890',@FriendlyName=N'SMOKE_ONLY',@SourceTopic=N'test',@OutputTotal=100,@Login=0,@RFID='';
  EXEC dbo.usp_Zigbee_SaveSnapshotV2 @DeviceIEEE='0xabcdef1234567890',@FriendlyName=N'SMOKE_ONLY',@SourceTopic=N'test',@OutputTotal=100,@Login=1,@RFID=@rfid;
  EXEC dbo.usp_Zigbee_SaveSnapshotV2 @DeviceIEEE='0xabcdef1234567890',@FriendlyName=N'SMOKE_ONLY',@SourceTopic=N'test',@OutputTotal=101,@Login=1,@RFID=@rfid;
  EXEC dbo.usp_Zigbee_SaveSnapshotV2 @DeviceIEEE='0xabcdef1234567890',@FriendlyName=N'SMOKE_ONLY',@SourceTopic=N'test',@OutputTotal=101,@Login=1,@RFID=@rfid;

  SELECT 'OK smoke (akan di-ROLLBACK)' AS Status;
  SELECT * FROM dbo.Zigbee_OutputLog WHERE DeviceIEEE='0xabcdef1234567890';
 END TRY
 BEGIN CATCH
  SELECT ERROR_MESSAGE() AS ErrorMessage;
 END CATCH
ROLLBACK TRANSACTION;
GO
