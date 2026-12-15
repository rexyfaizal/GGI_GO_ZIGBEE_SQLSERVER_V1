/*
 Update usp_Zigbee_SaveSnapshotV2 agar mendukung multi-proses per operator
 (tombol ganti proses di alat -> @ActiveProcessID).
 Jalankan SETELAH 09_output_location_link.sql dan 11_multi_process.sql.
 Aman dijalankan berulang (idempotent).
*/
USE [sewingiot];
GO

CREATE OR ALTER PROCEDURE dbo.usp_Zigbee_SaveSnapshotV2
 @DeviceIEEE      VARCHAR(24),
 @FriendlyName    NVARCHAR(100),
 @SourceTopic     NVARCHAR(200),
 @OutputTotal     BIGINT,
 @Login           TINYINT,
 @RFID            VARCHAR(10),
 @ActiveProcessID BIGINT = NULL
AS
BEGIN
 SET NOCOUNT ON;
 SET XACT_ABORT ON;

 DECLARE @Now DATETIME2(3)=SYSUTCDATETIME();
 DECLARE @OldTotal BIGINT=NULL,@OldLogin TINYINT=NULL,@OldRFID VARCHAR(10)=NULL;
 DECLARE @OldSeen DATETIME2(3)=NULL;
 DECLARE @Qty INT=0, @Result VARCHAR(40)='NO_CHANGE';
 DECLARE @RealRFID VARCHAR(10)=CASE WHEN @Login=1 THEN NULLIF(NULLIF(@RFID,''),'0000000000') ELSE NULL END;
 DECLARE @Nik NVARCHAR(255)=NULL,@Nama NVARCHAR(255)=NULL,@Factory NVARCHAR(255)=NULL,@Line NVARCHAR(30)=NULL,@Proses NVARCHAR(150)=NULL;
 DECLARE @LineID INT=NULL,@WoNo NVARCHAR(50)=NULL,@SmvProcessID BIGINT=NULL,@TargetPerHour DECIMAL(10,2)=NULL;
 DECLARE @UnsafeAttribution BIT=0;

 BEGIN TRANSACTION;
 SELECT @OldTotal=LastOutputTotal,@OldLogin=LastLogin,@OldRFID=LastRFID,@OldSeen=LastSeenUtc
 FROM dbo.Zigbee_DeviceState WITH (UPDLOCK,HOLDLOCK)
 WHERE DeviceIEEE=@DeviceIEEE;

 IF @OldTotal IS NULL
 BEGIN
  INSERT INTO dbo.Zigbee_DeviceState(DeviceIEEE,FriendlyName,LastOutputTotal,LastLogin,LastRFID,FirstSeenUtc,LastSeenUtc,LastStatus)
  VALUES(@DeviceIEEE,@FriendlyName,@OutputTotal,@Login,@RealRFID,@Now,@Now,'BASELINE');
  INSERT INTO dbo.Zigbee_DeviceEvent(DeviceIEEE,EventType,LoginStatus,RFID,DeviceTotal,Note)
  VALUES(@DeviceIEEE,'BASELINE',@Login,@RealRFID,@OutputTotal,N'Snapshot pertama = checkpoint; total historis tidak di-insert');
  SET @Result='BASELINE';
 END
 ELSE IF @OutputTotal<@OldTotal
 BEGIN
  INSERT INTO dbo.Zigbee_DeviceEvent(DeviceIEEE,EventType,LoginStatus,RFID,DeviceTotal,Note)
  VALUES(@DeviceIEEE,'COUNTER_BACKWARD',@Login,@RealRFID,@OutputTotal,CONCAT(N'checkpoint=',@OldTotal,N'; periksa reset / event terlambat'));
  UPDATE dbo.Zigbee_DeviceState SET LastSeenUtc=@Now,LastStatus='COUNTER_BACKWARD' WHERE DeviceIEEE=@DeviceIEEE;
  SET @Result='COUNTER_BACKWARD';
 END
 ELSE
 BEGIN
  IF @OldLogin<>@Login OR ISNULL(@OldRFID,'')<>ISNULL(@RealRFID,'')
  BEGIN
   INSERT INTO dbo.Zigbee_DeviceEvent(DeviceIEEE,EventType,LoginStatus,RFID,DeviceTotal,Note)
   VALUES(@DeviceIEEE,CASE WHEN @Login=0 THEN 'LOGOUT' WHEN @OldLogin=1 THEN 'SWITCH' ELSE 'LOGIN' END,
          @Login,@RealRFID,@OutputTotal,N'Login lokal firmware, belum diotorisasi SQL');
  END;

  IF @OutputTotal>@OldTotal
  BEGIN
   SET @Qty=CONVERT(INT,@OutputTotal-@OldTotal);
   IF @Login=1 AND @RealRFID IS NOT NULL
   BEGIN
    SELECT TOP (1)
           @Nik=LTRIM(RTRIM(nik)),
           @Nama=LTRIM(RTRIM(name)),
           @Factory=LTRIM(RTRIM(branchdetail))
      FROM dbo.employee
     WHERE LTRIM(RTRIM(rfid_no))=@RealRFID;

    IF @Nik IS NOT NULL
    BEGIN
     SELECT TOP (1) @LineID=l.LineID, @Line=LEFT(l.LineName,30), @Factory=COALESCE(NULLIF(l.Factory,''),@Factory)
       FROM dbo.Zigbee_LineOperator o
       JOIN dbo.Zigbee_Line l ON l.LineID=o.LineID
      WHERE o.NIK=@Nik AND o.ValidToUtc IS NULL;

     IF @LineID IS NOT NULL
     BEGIN
      SELECT TOP (1) @WoNo=w.WoNo
        FROM dbo.Zigbee_LineWO w
       WHERE w.LineID=@LineID AND w.ValidToUtc IS NULL;

      -- Prioritaskan proses aktif yang dipilih tombol ganti proses di alat
      IF @ActiveProcessID IS NOT NULL
      BEGIN
       SELECT TOP (1) @SmvProcessID=p.SmvProcessID, @Proses=LEFT(p.NamaProses,150), @TargetPerHour=p.TargetPerHour
         FROM dbo.Zigbee_OperatorProcess p
        WHERE p.NIK=@Nik AND p.SmvProcessID=@ActiveProcessID AND p.ValidToUtc IS NULL;
      END;

      -- Fallback: proses aktif pertama milik operator
      IF @SmvProcessID IS NULL
      BEGIN
       SELECT TOP (1) @SmvProcessID=p.SmvProcessID, @Proses=LEFT(p.NamaProses,150), @TargetPerHour=p.TargetPerHour
         FROM dbo.Zigbee_OperatorProcess p
        WHERE p.NIK=@Nik AND p.ValidToUtc IS NULL
        ORDER BY p.ValidFromUtc, p.ID;
      END;
     END;
    END;
   END;

   IF @OldLogin<>@Login OR ISNULL(@OldRFID,'')<>ISNULL(@RealRFID,'') OR
      @Login<>1 OR @RealRFID IS NULL OR DATEDIFF(SECOND,@OldSeen,@Now)>28800
      SET @UnsafeAttribution=1;

   INSERT INTO dbo.Zigbee_OutputLog(DeviceIEEE,FriendlyName,EventTimeUtc,DeviceTotal,QtyDelta,
       RFID,NIK,Nama,Factory,Line,Proses,WoNo,SmvProcessID,TargetPerHour,RecordStatus,SourceTopic)
   VALUES(@DeviceIEEE,@FriendlyName,@Now,@OutputTotal,@Qty,
       @RealRFID,@Nik,@Nama,@Factory,@Line,@Proses,@WoNo,@SmvProcessID,@TargetPerHour,
       CASE WHEN @Nik IS NULL OR @UnsafeAttribution=1 THEN 'UNASSIGNED' ELSE 'ACCEPTED' END,
       @SourceTopic);

   IF @Nik IS NULL OR @UnsafeAttribution=1
   BEGIN
    SET @Result='UNASSIGNED';
    INSERT INTO dbo.Zigbee_DeviceEvent(DeviceIEEE,EventType,LoginStatus,RFID,DeviceTotal,Note)
    VALUES(@DeviceIEEE,'ATTRIBUTION_REVIEW',@Login,@RealRFID,@OutputTotal,
        N'Operator tidak ditemukan di dbo.employee / sesi berubah / laporan terlambat');
   END
   ELSE SET @Result='INSERTED';
  END;

  UPDATE dbo.Zigbee_DeviceState
     SET FriendlyName=@FriendlyName,LastOutputTotal=@OutputTotal,LastLogin=@Login,
         LastRFID=@RealRFID,LastSeenUtc=@Now,LastStatus=@Result
   WHERE DeviceIEEE=@DeviceIEEE;
 END;
 COMMIT TRANSACTION;
 SELECT @Result AS Result,@Qty AS QtyDelta;
END;
GO

PRINT N'usp_Zigbee_SaveSnapshotV2 siap menerima @ActiveProcessID (ganti proses di alat).';
GO
