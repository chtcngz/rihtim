FROM busybox:1.37.0
COPY www /www
EXPOSE 8080
CMD ["httpd","-f","-v","-p","8080","-h","/www"]
